# Copyright Mondoo, Inc. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1
# AWS CLI validation.

import re
import shlex
import sqlite3
import subprocess
import sys

from pathlib import Path

from common import (
    FAILURES,
    CONTENT_DIR,
    extract_command_sources,
    extract_inline_commands,
    policy_relpath,
    split_commands,
    truncate_cmd,
)


# ---------------------------------------------------------------------------
# AWS validation
# ---------------------------------------------------------------------------
#
# The AWS commands database is built in-memory at validation time by
# reading the command index that AWS CLI v2 ships for its autocompletion. The
# index lists the commands and flags as the CLI exposes them. The botocore
# service models do not: the CLI renames arguments (`version` of
# `eks update-cluster-version` is `--kubernetes-version`) and replaces whole
# operations (`emr terminate-job-flows` is `emr terminate-clusters`). Reading it
# avoids shipping a large, frequently-churning aws_commands.json in the repo.
# Requires the AWS CLI v2 to be installed in the environment running validation.

AWS_POLICY_FILES = [
    CONTENT_DIR / "mondoo-aws-security.mql.yaml",
    CONTENT_DIR / "mondoo-aws-resilience.mql.yaml",
]

# Global flags available on every AWS CLI command.
AWS_GLOBAL_FLAGS = [
    "--ca-bundle",
    "--cli-auto-prompt",
    "--cli-binary-format",
    "--cli-connect-timeout",
    "--cli-error-format",
    "--cli-input-json",
    "--cli-input-yaml",
    "--cli-read-timeout",
    "--color",
    "--debug",
    "--endpoint-url",
    "--generate-cli-skeleton",
    "--no-cli-auto-prompt",
    "--no-cli-pager",
    "--no-paginate",
    "--no-sign-request",
    "--no-verify-ssl",
    "--output",
    "--profile",
    "--query",
    "--region",
    "--version",
]


def _load_aws_service_ops(
    index: sqlite3.Connection, service: str
) -> tuple[list[str], dict[str, list[str]], dict[str, list[str]], dict[str, list[str]]]:
    """Read one service from the CLI's command index and return
    (subcommands, {subcommand: flags}, {subcommand: required flags},
    {subcommand: boolean flags}) exactly as the AWS CLI exposes them.

    A boolean parameter is a flag that takes no value. Most have a
    `--name`/`--no-name` pair, and both forms are listed. Commands that take
    positional arguments, such as `aws s3 cp`, are left out of the boolean map:
    a bare word after a flag is not a stray value there.
    """
    parent = f"aws.{service}"
    subcommands = [
        command
        for (command,) in index.execute(
            "SELECT command FROM command_table WHERE parent = ? ORDER BY command", (parent,)
        )
    ]
    flag_map: dict[str, list[str]] = {name: [] for name in subcommands}
    required_map: dict[str, list[str]] = {name: [] for name in subcommands}
    boolean_map: dict[str, list[str]] = {name: [] for name in subcommands}
    positional: set[str] = set()
    for command, argname, type_name, required, is_positional in index.execute(
        "SELECT command, argname, type_name, required, positional_arg FROM param_table"
        " WHERE parent = ? ORDER BY argname",
        (parent,),
    ):
        if is_positional and is_positional != "0":
            positional.add(command)
            continue
        flag_map[command].append(f"--{argname}")
        if required:
            required_map[command].append(f"--{argname}")
        if type_name == "boolean":
            boolean_map[command].append(f"--{argname}")
    for command in positional:
        del boolean_map[command]
    return subcommands, flag_map, required_map, boolean_map


def detect_aws_services_from_policy() -> list[str]:
    """Return the set of top-level aws CLI services used in the AWS policies."""
    content = "\n".join(f.read_text() for f in AWS_POLICY_FILES if f.exists())
    if not content:
        return []

    services = set()
    blocks = [m.group(1) for m in re.finditer(r"```bash\s*\n(.*?)```", content, re.DOTALL)]
    # Prose spans are scanned too, and the model for a service they are the
    # only mention of still has to be loaded. Miss them here and every
    # `aws organizations ...` quoted in a description comes back as
    # "unknown service", which reads as a content defect and is not one.
    blocks += [text for text, _, _ in extract_inline_commands(content)]
    for block in blocks:
        joined = re.sub(r"\\\s*\n\s*", " ", block)
        for line in joined.split("\n"):
            line = line.strip()
            if line.startswith("aws "):
                parts = line.split()
                if len(parts) >= 2 and not parts[1].startswith("-"):
                    services.add(parts[1])
    return sorted(services)


def find_aws_command_index() -> Path | None:
    """Locate the `ac.index` SQLite database bundled with AWS CLI v2.

    Handles both install layouts:
      - Homebrew / pip:      `.../lib/python3.X/site-packages/awscli/data/ac.index`
      - Official installer:  `.../aws-cli/v2/<ver>/dist/awscli/data/ac.index`

    Returns None if AWS CLI v2 is not installed or the index is missing.
    """
    aws_path = subprocess.run(
        ["which", "aws"], capture_output=True, text=True
    ).stdout.strip()
    if not aws_path:
        return None

    real_path = Path(aws_path).resolve()
    # The install root is usually 2–3 ancestors above the aws binary.
    search_roots = [real_path.parent.parent, real_path.parent.parent.parent]
    for root in search_roots:
        for pattern in (
            "**/dist/awscli/data/ac.index",
            "**/site-packages/awscli/data/ac.index",
        ):
            candidates = list(root.glob(pattern))
            if candidates:
                return candidates[0]
    return None


def build_aws_commands_db() -> tuple[
    dict[str, list[str]], dict[str, list[str]], dict[str, list[str]]
]:
    """Build an in-memory AWS commands database from the command
    index bundled with AWS CLI v2, scoped to services used in the AWS policy.

    Returns ({"<service>": [subcommands], "<service> <subcommand>": [flags]},
    {"<service> <subcommand>": [required flags]},
    {"<service> <subcommand>": [boolean flags]}). All are empty if the policy
    file has no aws commands. Exits with a helpful error if the AWS CLI v2 is
    not installed.
    """
    services = detect_aws_services_from_policy()
    if not services:
        return {}, {}, {}

    index_path = find_aws_command_index()
    if not index_path:
        print(
            "Error: AWS CLI v2 not found in PATH.\n"
            "\n"
            "Validating aws remediation commands requires the AWS CLI v2 to\n"
            "be installed locally — the command index bundled with\n"
            "the CLI is the source of truth for valid commands and flags.\n"
            "The AWS CLI v1 (pip-installed) is not supported.\n"
            "\n"
            "Install options:\n"
            "  macOS (Homebrew): brew install awscli\n"
            "  macOS (pkg):      https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html#getting-started-install-macos\n"
            "  Linux:            https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html#cliv2-linux-install\n"
            "  Windows:          https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html#cliv2-windows-install\n"
            "\n"
            "After installing, ensure `aws` is on your PATH and re-run:\n"
            f"  python3 {sys.argv[0]} aws\n"
            "\n"
            "To skip aws validation, run a different target instead\n"
            "(e.g. `azure`, `oci`, or `gcp`).",
            file=sys.stderr,
        )
        sys.exit(1)

    commands: dict[str, list[str]] = {}
    required: dict[str, list[str]] = {}
    booleans: dict[str, list[str]] = {}
    index = sqlite3.connect(f"{index_path.as_uri()}?mode=ro", uri=True)
    for cli_name in services:
        subcommands, flag_map, required_map, boolean_map = _load_aws_service_ops(index, cli_name)
        if not subcommands:
            print(f"Warning: AWS service '{cli_name}' not found in {index_path}", file=sys.stderr)
            continue
        commands[cli_name] = subcommands
        for subcmd, flags in flag_map.items():
            commands[f"{cli_name} {subcmd}"] = sorted(set(flags + AWS_GLOBAL_FLAGS))
        for subcmd, req in required_map.items():
            required[f"{cli_name} {subcmd}"] = req
        for subcmd, flags in boolean_map.items():
            booleans[f"{cli_name} {subcmd}"] = flags
    index.close()
    return commands, required, booleans


def parse_aws_command(cmd: str) -> tuple[str, str, list[str]]:
    """Parse an aws command into (service, subcommand, flags).

    Always returns a non-empty service when the command starts with 'aws'
    followed by at least one non-flag token, so the caller can report
    unknown services/subcommands instead of silently skipping them.
    """
    try:
        tokens = shlex.split(cmd)
    except ValueError:
        tokens = cmd.split()

    if len(tokens) < 2 or tokens[0] != "aws":
        return "", "", []

    service = tokens[1]
    if service.startswith("-"):
        return "", "", []

    subcommand = ""
    flags = []
    for token in tokens[2:]:
        if token.startswith("--"):
            flags.append(token.split("=")[0])
        elif not subcommand and not token.startswith("-"):
            subcommand = token

    return service, subcommand, flags


# `aws <service> wait` takes a waiter name as its own argument, so the word after
# it is not a flag of the subcommand and there is nothing further to check.
AWS_CLI_WAIT_SUBCOMMAND = "wait"

# Global flags that take no value.
AWS_GLOBAL_BOOLEAN_FLAGS = {
    "--cli-auto-prompt",
    "--debug",
    "--no-cli-auto-prompt",
    "--no-cli-pager",
    "--no-paginate",
    "--no-sign-request",
    "--no-verify-ssl",
    "--version",
}

# Tokens that end the aws command itself: what follows belongs to the shell.
_SHELL_OPERATORS = {"|", "||", "&&", ";", "&", ">", ">>", "<", "2>", "2>&1", ")"}


def boolean_flag_value_errors(cmd: str, boolean_flags: set[str]) -> list[str]:
    """Return an error for each boolean flag that is given a value.

    A boolean parameter is `--name` or `--no-name` and takes no value, so
    `--include-shadow-trails false` leaves `false` as a stray argument and the
    CLI exits with `Unknown options: false`, and `--name=false` is rejected as
    an explicit argument. Neither shows up as an unknown flag, which is all the
    flag check looks at.
    """
    try:
        tokens = shlex.split(cmd)
    except ValueError:
        tokens = cmd.split()
    errors = []
    for i, token in enumerate(tokens):
        if not token.startswith("--"):
            continue
        name, eq, value = token.partition("=")
        if name not in boolean_flags:
            continue
        if eq:
            errors.append(f"boolean flag '{name}' takes no value, got '{value}'")
            continue
        if i + 1 < len(tokens):
            nxt = tokens[i + 1]
            if not nxt.startswith("-") and nxt not in _SHELL_OPERATORS:
                errors.append(f"boolean flag '{name}' takes no value, got '{nxt}'")
    return errors


# Supplying either of these replaces the whole argument list, so no individual
# parameter is required alongside them.
AWS_CLI_WHOLE_INPUT_FLAGS = {"--cli-input-json", "--cli-input-yaml", "--generate-cli-skeleton"}


# Required booleans whose negated form the CLI renames to a word of its own, so
# it does not start with `--no-`.
AWS_CLI_NEGATED_FORMS = {"--egress": "--ingress"}


def _missing_required_flags(
    key: str, flags: list[str], required_db: dict[str, list[str]]
) -> list[str]:
    """Return the required parameters `key` needs that `flags` does not supply.

    A required boolean is satisfied by either form, so `--no-publicly-accessible`
    counts as supplying `--publicly-accessible`.
    """
    required = required_db.get(key)
    if not required:
        return []
    if AWS_CLI_WHOLE_INPUT_FLAGS.intersection(flags):
        return []
    supplied = set(flags)
    missing = []
    for flag in required:
        if flag in supplied:
            continue
        if AWS_CLI_NEGATED_FORMS.get(flag, "--no-" + flag[2:]) in supplied:
            continue
        missing.append(flag)
    return missing


def validate_aws_command(
    service: str,
    subcommand: str,
    flags: list[str],
    commands_db: dict[str, list[str]],
    required_db: dict[str, list[str]] | None = None,
) -> tuple[bool, list[str]]:
    """Validate a parsed AWS command against the commands database."""
    errors = []
    required_db = required_db or {}

    if service not in commands_db:
        errors.append(f"unknown service '{service}'")
        return False, errors

    if not subcommand:
        errors.append(f"missing subcommand for '{service}'")
        return False, errors

    # Audit blocks sometimes loop over a set of related operations with the
    # subcommand held in a shell variable (`for cmd in list-x list-y; do aws
    # sagemaker $cmd ...`). There is no literal name to check, so accept it
    # rather than report the variable as an unknown subcommand.
    if subcommand.startswith("$"):
        return True, []

    if subcommand == AWS_CLI_WAIT_SUBCOMMAND:
        return True, []

    valid_subcommands = commands_db[service]
    if subcommand not in valid_subcommands:
        errors.append(f"unknown subcommand '{service} {subcommand}'")
        return False, errors

    key = f"{service} {subcommand}"
    if key in commands_db:
        valid_flags = set(commands_db[key])
        for flag in flags:
            if flag not in valid_flags:
                errors.append(f"unknown flag '{flag}' for '{service} {subcommand}'")

    for flag in _missing_required_flags(key, flags, required_db):
        errors.append(f"missing required parameter '{flag}' for '{service} {subcommand}'")

    return len(errors) == 0, errors


def validate_aws() -> tuple[int, int]:
    """Validate AWS CLI commands. Returns (pass_count, fail_count)."""
    for policy_file in AWS_POLICY_FILES:
        if not policy_file.exists():
            print(f"Error: Policy file not found: {policy_file}", file=sys.stderr)
            sys.exit(1)

    commands_db, required_db, boolean_db = build_aws_commands_db()
    if not commands_db:
        return 0, 0

    pass_count = 0
    fail_count = 0

    for policy_file in AWS_POLICY_FILES:
        content = policy_file.read_text()
        blocks = extract_command_sources(content, include_audit=True)

        relpath = policy_relpath(policy_file)

        for block_text, block_line, uid, from_prose in blocks:
            commands = split_commands(block_text, "aws", block_line)
            for cmd, line_num in commands:
                service, subcommand, flags = parse_aws_command(cmd)

                if not service:
                    continue

                is_valid, errors = validate_aws_command(
                    service,
                    subcommand,
                    flags,
                    commands_db,
                    # A sentence quoting `aws s3api put-bucket-policy --policy
                    # ...` is naming the call, not writing it out, so required
                    # parameters are not expected. Flags it does name are still
                    # checked, which is the point.
                    {} if from_prose else required_db,
                )
                key = f"{service} {subcommand}"
                # boolean_db holds the commands without positional arguments, so a
                # bare word after a boolean flag can only be a stray value.
                if key in boolean_db:
                    bool_errors = boolean_flag_value_errors(
                        cmd, set(boolean_db[key]) | AWS_GLOBAL_BOOLEAN_FLAGS
                    )
                    if bool_errors:
                        is_valid = False
                        errors = errors + bool_errors

                if is_valid:
                    print(f"[PASS] {uid}")
                    print(f"       {truncate_cmd(cmd)}")
                    pass_count += 1
                else:
                    print(f"[FAIL] {uid}")
                    print(f"       {truncate_cmd(cmd)}")
                    for error in errors:
                        print(f"       {error}")
                    fail_count += 1
                    FAILURES.append({
                        "file": relpath,
                        "line": line_num,
                        "uid": uid,
                        "command": truncate_cmd(cmd),
                        "errors": errors,
                        "cloud": "aws",
                    })

    return pass_count, fail_count
