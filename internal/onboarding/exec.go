// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// A package that executes onboarding code.
package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver"
	"github.com/abiosoft/colima/util/terminal"
	"github.com/cockroachdb/errors"
	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hc-install/product"
	"github.com/hashicorp/hc-install/releases"
	"github.com/hashicorp/terraform-exec/tfexec"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/rs/zerolog/log"
	"go.mondoo.com/cnspec/internal/reportfile"
	"go.mondoo.com/mql/cli/components"
	"go.mondoo.com/mql/cli/theme"
)

// WriteHCL Writes the generated HCL code
func WriteHCL(hcl string, location string, identifier string) (string, error) {
	// Determine write location
	dirname, err := getOutputDirPath(location, identifier)
	if err != nil {
		return "", err
	}

	if err := prepareDir(dirname); err != nil {
		return "", err
	}

	// Create HCL file. The code can hold credentials, so only its owner can read
	// it, also when it replaces the content of an existing file.
	f, err := reportfile.Create(filepath.Join(dirname, "main.tf"))
	if err != nil {
		return "", err
	}
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.WriteString(hcl)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}

	return dirname, nil
}

// prepareDir creates a directory that only the current user can access. An
// existing directory keeps its mode. It must belong to the current user, and other
// users must not be able to write to it, because Terraform runs every .tf file and
// cnspec runs the Terraform binary it finds there.
func prepareDir(dirname string) error {
	info, err := os.Stat(dirname)
	if os.IsNotExist(err) {
		return os.MkdirAll(dirname, 0o700)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("output location %s already exists and is a file", dirname)
	}
	return checkDirAccess(dirname, info)
}

// terraformInstallDir is where cnspec keeps the Terraform version it downloads. The
// instructions for a later run name the binary, so it must still be there after
// cnspec exits.
func terraformInstallDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "mondoo", "terraform", installTerraformVersion), nil
}

// getOutputDirPath determine output directory location based on how the output location was set
func getOutputDirPath(location string, identifier string) (string, error) {
	// determine code output path
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	// If location was passed, return that location
	if location != "" {
		return filepath.FromSlash(location), nil
	}

	// If location was not passed, assemble it with mondoo from os homedir
	// @afiune we should have this location somewhere, look it up
	return filepath.FromSlash(fmt.Sprintf(
		"%s/%s/%s/%s/%s",
		home, ".config", "mondoo", "onboarding", identifier,
	)), nil
}

// Execute a terraform plan & apply.
//
// It returns a true which indicates that terraform apply was executed, this is useful
// for callers to display a success message or not
func TerraformPlanAndExecute(workingDir string) (applied bool, err error) {
	// Terraform writes its state and plan with the default mode, and both can hold
	// credentials.
	defer ownerOnlyFiles()()

	// Ensure Terraform is installed
	tf, err := LocateOrInstallTerraform(false, workingDir)
	if err != nil {
		return
	}

	// Initialize tf project
	if err = TerraformInit(tf); err != nil {
		return
	}

	// Write plan
	changes, err := TerraformExecPlan(tf)
	if err != nil {
		return
	}

	// Display changes and determine if apply should proceed
	proceed, err := DisplayTerraformPlanChanges(tf, *changes)
	if err != nil {
		return
	}

	// If not proceed; display guidance on how to continue outside of this session
	if !proceed {
		fmt.Println(provideGuidanceAfterExit(true, tf.WorkingDir(), tf.ExecPath()))
		return
	}

	// Apply plan
	applied = true
	if err = TerraformExecApply(tf); err != nil {
		err = errors.New(provideGuidanceAfterFailure(err, tf.WorkingDir(), tf.ExecPath()))
	}

	return
}

type terraformVersion struct {
	Version string `json:"terraform_version"`
}

// LocateOrInstallTerraform Determine if terraform is installed, if that version is new enough,
// and if not install a binary of the correct version into terraformInstallDir
//
// forceInstall: if set always install that binary
func LocateOrInstallTerraform(forceInstall bool, workingDir string) (*tfexec.Terraform, error) {
	// find existing binary if not force install
	execPath, _ := exec.LookPath("terraform")
	if execPath != "" {
		log.Info().Msgf("existing Terraform path %s", theme.DefaultTheme.Primary(execPath))
	}

	existingVersionOk := false
	if !forceInstall && execPath != "" {
		// Test if it's an OK version
		requiredVersion := requiredTerraformVersion
		constraint, _ := semver.NewConstraint(requiredVersion)

		// Extract tf version && check for unsupportedExistingVersion
		out, err := exec.Command("terraform", "--version", "--json").Output()
		if err != nil {
			return nil,
				errors.Wrap(err,
					fmt.Sprintf("failed to collect version from existing Terraform install (%s)", execPath),
				)
		}

		// If this version supports checking the version via --version --json, check if we can use it
		var data terraformVersion
		unsupportedVersionCheck := false
		err = json.Unmarshal(out, &data)
		if err != nil {
			// If this version does not support checking version via  --version --json, report and install new
			log.Warn().Msgf(
				"existing Terraform version cannot be used, version doesn't meet requirement %s, "+
					"installing a separate version",
				theme.DefaultTheme.Secondary(requiredVersion),
			)
			unsupportedVersionCheck = true
		}
		log.Info().Msgf("existing Terraform version %s", theme.DefaultTheme.Secondary(data.Version))

		// Parse into new semver
		if !unsupportedVersionCheck {
			tfVersion, err := semver.NewVersion(data.Version)
			if err != nil {
				return nil,
					errors.Wrap(err,
						fmt.Sprintf("version from existing Terraform install is invalid (%s)", data.Version),
					)
			}

			// Test if it matches
			existingVersionOk, _ = constraint.Validate(tfVersion)
			if !existingVersionOk {
				log.Info().Msgf(
					"existing Terraform version cannot be used, version %s doesn't meet requirement %s, "+
						"installing a separate version\n",
					theme.DefaultTheme.Error(data.Version),
					theme.DefaultTheme.Success(requiredVersion),
				)
			}
			log.Info().Msg("using existing Terraform install")
		}
	}

	if !existingVersionOk {
		// If forceInstall was true or the existing version couldn't be used, install it
		installDir, err := terraformInstallDir()
		if err != nil {
			return nil, err
		}
		if err := prepareDir(installDir); err != nil {
			return nil, err
		}
		installer := &releases.ExactVersion{
			Product:    product.Terraform,
			Version:    version.Must(version.NewVersion(installTerraformVersion)),
			InstallDir: installDir,
		}

		log.Info().Msgf("installing Terraform version %s", theme.DefaultTheme.Primary(installTerraformVersion))
		installPath, err := installer.Install(context.Background())
		if err != nil {
			return nil, errors.Wrap(err, "error installing terraform")
		}
		execPath = installPath
	}

	return newTf(workingDir, execPath)
}

// helper function to create new *tfexec.Terraform object and return useful error if not found
func newTf(workingDir string, execPath string) (*tfexec.Terraform, error) {
	// Create new tf object
	tf, err := tfexec.NewTerraform(workingDir, execPath)
	if err != nil {
		return nil, errors.Wrap(err, "could not locate terraform binary")
	}

	return tf, nil
}

func TerraformInit(tf *tfexec.Terraform) error {
	vw := terminal.NewVerboseWriter(10)
	tf.SetStdout(vw)
	tf.SetStderr(vw)
	defer vw.Close()

	log.Info().Msgf("initializing automation code %s", theme.DefaultTheme.Primary("(terraform init)"))
	if err := tf.Init(context.Background(), tfexec.Upgrade(true)); err != nil {
		return errors.Wrap(err, "failed to execute terraform init")
	}

	return nil
}

// TerraformExecPlan Run terraform plan using the workingDir from *tfexec.Terraform
//
// - Run plan
// - Get plan file details (returned)
func TerraformExecPlan(tf *tfexec.Terraform) (*TfPlanChangesSummary, error) {
	vw := terminal.NewVerboseWriter(10)
	tf.SetStdout(vw)
	tf.SetStderr(vw)

	log.Info().Msgf("creating execution plan %s", theme.DefaultTheme.Primary("(terraform plan)"))
	if _, err := tf.Plan(context.Background(), tfexec.Out("tfplan.json")); err != nil {
		vw.Close()
		return nil, err
	}

	// disable virtual terminal output since the following command overloads the terminal
	vw.Close()
	tf.SetStdout(io.Discard)

	return processTfPlanChangesSummary(tf)
}

func processTfPlanChangesSummary(tf *tfexec.Terraform) (*TfPlanChangesSummary, error) {
	// Extract changes from tf plan
	log.Info().Msg("getting terraform plan details")
	plan, err := tf.ShowPlanFile(context.Background(), "tfplan.json")
	if err != nil {
		return nil, errors.Wrap(err, "failed to inspect terraform plan")
	}

	return parseTfPlanOutput(plan), nil
}

func parseTfPlanOutput(plan *tfjson.Plan) *TfPlanChangesSummary {
	// Build output of changes
	resourceCreate := 0
	resourceDelete := 0
	resourceUpdate := 0
	resourceReplace := 0

	for _, c := range plan.ResourceChanges {
		switch {
		case c.Change.Actions.Create():
			resourceCreate++
		case c.Change.Actions.Delete():
			resourceDelete++
		case c.Change.Actions.Update():
			resourceUpdate++
		case c.Change.Actions.Replace():
			resourceReplace++
		}
	}

	return &TfPlanChangesSummary{
		plan:    plan,
		create:  resourceCreate,
		deleted: resourceDelete,
		update:  resourceUpdate,
		replace: resourceReplace,
	}
}

// TerraformExecApply Run terraform apply using the workingDir from *tfexec.Terraform
//
// - Run plan
// - Get plan file details (returned)
func TerraformExecApply(tf *tfexec.Terraform) error {
	vw := terminal.NewVerboseWriter(10)
	tf.SetStdout(vw)
	tf.SetStderr(vw)
	defer vw.Close()

	log.Info().Msgf("running automation %s", theme.DefaultTheme.Primary("(terraform apply)"))
	return tf.Apply(context.Background())
}

type TfPlanChangesSummary struct {
	plan    *tfjson.Plan
	create  int
	deleted int
	update  int
	replace int
}

func provideGuidanceAfterFailure(err error, workingDir string, binaryLocation string) string {
	out := new(strings.Builder)
	fmt.Fprintf(out, "\n\n%s\n\n", err.Error())
	fmt.Fprintln(out, strings.Repeat("-", 80))
	fmt.Fprint(out, "Terraform encountered an error (see above)\n\n")
	fmt.Fprintf(out, "The Terraform code, state, and plan output have been saved in %s.\n\n", workingDir)
	fmt.Fprintln(out, "Once the issues have been resolved, the integration can be continued using the following commands:")
	fmt.Fprintf(out, "  cd %s\n", workingDir)
	fmt.Fprintf(out, "  %s apply\n\n", binaryLocation)
	fmt.Fprintln(out, "Should you simply want to clean up the failed deployment, use the following commands:")
	fmt.Fprintf(out, "  cd %s\n", workingDir)
	fmt.Fprintf(out, "  %s destroy\n\n", binaryLocation)

	return out.String()
}

// DisplayTerraformPlanChanges used to display the results of a plan
//
// returns true if apply should run, false to exit
func DisplayTerraformPlanChanges(tf *tfexec.Terraform, data TfPlanChangesSummary) (bool, error) {
	// Prompt for next steps
	prompt := true
	previewShown := false
	var answer int

	// Displaying resources
	for prompt {
		id := promptForTerraformNextSteps(&previewShown, data)

		switch {
		case id == 1 && !previewShown:
			fmt.Println(buildHumanReadablePlannedActions(tf.WorkingDir(), tf.ExecPath(), data.plan.ResourceChanges))
		default:
			answer = id
			prompt = false
		}

		if id == 1 && !previewShown {
			previewShown = true
		}
	}

	// Run apply
	if answer == 0 {
		return true, nil
	}

	// Quit
	return false, nil
}

// buildHumanReadablePlannedActions creates a summarized listing of expected changes from Terraform
func buildHumanReadablePlannedActions(workingDir, execPath string, data []*tfjson.ResourceChange) string {
	outputString := strings.Builder{}
	outputString.WriteString("Resource details:\n")

	for _, c := range data {
		fmt.Fprintf(&outputString, "  %s.%s will be %s\n", c.Type, c.Name,
			createOrDestroy(
				c.Change.Actions.Create(),
				c.Change.Actions.Delete(),
				c.Change.Actions.Update(),
				c.Change.Actions.Read(),
				c.Change.Actions.NoOp(),
				c.Change.Actions.Replace(),
				c.Change.Actions.CreateBeforeDestroy(),
				c.Change.Actions.DestroyBeforeCreate(),
			),
		)
	}
	outputString.WriteString("\n")
	fmt.Fprintf(&outputString,
		"More details can be viewed by running:\n\n  cd %s\n  %s show tfplan.json",
		workingDir, execPath,
	)
	outputString.WriteString("\n")
	return outputString.String()
}

// used to create suitable response messages when showing actions tf will take as a result of a plan execution
func createOrDestroy(create, destroy, update, read, noop, replace, createBfDestroy, destroyBfCreate bool) string {
	switch {
	case create:
		return theme.DefaultTheme.Success("created")
	case destroy:
		return theme.DefaultTheme.Error("destroyed")
	case update:
		return theme.DefaultTheme.Primary("updated")
	case read:
		return theme.DefaultTheme.Secondary("read")
	case replace:
		return theme.DefaultTheme.Primary("replaced")
	case createBfDestroy:
		return theme.DefaultTheme.Success("created before destroy")
	case destroyBfCreate:
		return theme.DefaultTheme.Error("destroyed before create")
	case noop:
		return "(noop)"
	default:
		return "unchanged"
	}
}

type simpleOption string

func (s simpleOption) Display() string {
	return string(s)
}

// Simple helper to prompt for next steps after TF plan
func promptForTerraformNextSteps(previewShown *bool, data TfPlanChangesSummary) int {
	options := []simpleOption{
		"Continue to apply changes",
	}

	// Omit option to show details if we already have
	if !*previewShown {
		options = append(options, "Show details")
	}
	options = append(options, "Quit")

	return components.Select(
		fmt.Sprintf(
			"The automation will create %d resources, delete %d resources, update %d resources, and replace %d resources.",
			data.create, data.deleted, data.update, data.replace,
		),
		options,
	)
}

// this helper function is called when the entire generation/apply flow is not completed; it provides
// guidance on how to proceed from the last point of execution
func provideGuidanceAfterExit(initRun bool, workingDir string, binaryLocation string) string {
	out := new(strings.Builder)
	fmt.Fprintf(out,
		"\nAutomation code and plan output saved in %s\n\n",
		theme.DefaultTheme.Secondary(workingDir),
	)
	fmt.Fprintf(out,
		"The generated code can be executed at any point in the future using the following commands:\n",
	)
	fmt.Fprintf(out,
		"  cd %s\n",
		workingDir,
	)

	if !initRun {
		fmt.Fprintf(out, "  %s init\n", binaryLocation)
	}

	fmt.Fprintf(out, "  %s plan\n", binaryLocation)
	fmt.Fprintf(out, "  %s apply\n\n", binaryLocation)
	return out.String()
}
