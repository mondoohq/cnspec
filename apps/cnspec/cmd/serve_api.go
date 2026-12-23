// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	cnspec_config "go.mondoo.com/cnspec/apps/cnspec/cmd/config"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/cnspec/policy/scan"
	"go.mondoo.com/mql/cli/config"
	"go.mondoo.com/mql/logger"
	"go.mondoo.com/mql/providers-sdk/v1/recording"
	"go.mondoo.com/mql/providers-sdk/v1/upstream"
)

func init() {
	serveApiCmd.Flags().String("address", "127.0.0.1", "Set the address to listen on")
	serveApiCmd.Flags().Uint("port", 8080, "Set the port to listen on")
	serveApiCmd.Flags().Uint("http-timeout", 30, "Set the timeout for HTTP requests in seconds")
	_ = serveApiCmd.Flags().MarkHidden("http-timeout")
	rootCmd.AddCommand(serveApiCmd)
}

var serveApiCmd = &cobra.Command{
	Use:    "serve-api",
	Hidden: true,
	Short:  "EXPERIMENTAL: Serve a REST API for running scans",
	PreRun: func(cmd *cobra.Command, args []string) {
		_ = viper.BindPFlag("port", cmd.Flags().Lookup("port"))
		_ = viper.BindPFlag("address", cmd.Flags().Lookup("address"))
		_ = viper.BindPFlag("http-timeout", cmd.Flags().Lookup("http-timeout"))

		logger.StandardZerologLogger()

		// TODO: will be added later
		// viper.BindPFlag("token", cmd.Flags().Lookup("token"))
		// viper.BindPFlag("token-file-path", cmd.Flags().Lookup("token-file-path"))
	},
	Run: func(cmd *cobra.Command, args []string) {
		log.Warn().Msg("this is an experimental feature, use at your own risk")
		opts, optsErr := cnspec_config.ReadConfig()
		if optsErr != nil {
			log.Fatal().Err(optsErr).Msg("could not load configuration")
		}
		config.DisplayUsedConfig()

		serviceAccount := opts.GetServiceCredential()
		if serviceAccount == nil {
			log.Fatal().Msg("no service account configured")
		}

		log.Info().Msg(credentialsNote(&opts.Config))
		upstreamConfig := upstream.UpstreamConfig{
			SpaceMrn:    opts.GetParentMrn(),
			ApiEndpoint: opts.UpstreamApiEndpoint(),
			ApiProxy:    opts.APIProxy,
			Incognito:   false, // because we serve, we interact with upstream, never incognito
			Creds:       serviceAccount,
		}

		enabledAutoUpdate := AutoUpdateEnabled()

		scanner := scan.NewLocalScanner(
			scan.WithAutoUpdate(enabledAutoUpdate),
			scan.WithUpstream(&upstreamConfig),
			scan.DisableProgressBar(),
			scan.WithRecording(recording.Null{}),
			scan.WithScanSource(scan.ScanSourceService),
			// Each run here is a remote request to the scan API.
			scan.WithActivityTrigger(policy.AssetActivityTrigger_ASSET_ACTIVITY_TRIGGER_TRIGGERED),
		)
		if err := scanner.EnableQueue(); err != nil {
			log.Fatal().Err(err).Msg("could not enable scan queue")
		}

		addressOpt := viper.GetString("address")
		portOpt := viper.GetInt("port")
		bind, err := getHttpBind(addressOpt, portOpt)
		if err != nil {
			log.Fatal().Err(err).Msg("failed to create HTTP bind")
		}

		uri, err := url.Parse(bind)
		if err != nil {
			log.Fatal().Err(err).Str("binding", bind).Msg("failed to parse binding")
		}

		mux := http.NewServeMux()
		server := scan.NewScanServer(scanner)
		log.Info().Str("url", "/Scan/").Msg("enable Scanner API")
		mux.Handle("/Scan/", server)

		if err := bindHTTP(mux, uri, time.Duration(viper.GetUint("http-timeout"))*time.Second); err != nil {
			log.Fatal().Err(err).Msg("failed to bind http server")
		}
	},
}

// newAPIServer returns a server that gives a client timeout to send the headers
// of a request, and timeout again to send its body, and closes a connection that
// is idle for that long. How long a request takes to answer has no limit, since
// a synchronous scan can run for minutes. For the same reason ReadTimeout is not
// used: it still applies while the handler runs and would cancel the request's
// context. A timeout of zero disables all of this.
func newAPIServer(handler http.Handler, timeout time.Duration) *http.Server {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: timeout,
		IdleTimeout:       timeout,
	}
	if timeout > 0 {
		server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && r.Body != http.NoBody {
				rc := http.NewResponseController(w)
				if err := rc.SetReadDeadline(time.Now().Add(timeout)); err == nil {
					r.Body = &deadlineBody{ReadCloser: r.Body, rc: rc}
				}
			}
			handler.ServeHTTP(w, r)
		})
	}
	return server
}

// deadlineBody removes the connection's read deadline once the body is read.
type deadlineBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

func bindHTTP(mux http.Handler, uri *url.URL, timeout time.Duration) error {
	addr := uri.Host
	log.Info().Str("address", addr).Msg("start http server")

	server := newAPIServer(mux, timeout)

	var tcpListener net.Listener
	var err error

	// http listener
	tcpListener, err = net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	done := make(chan bool, 1)
	quit := make(chan os.Signal, 1)

	signal.Notify(quit, os.Interrupt)

	// graceful shutdown function
	go func() {
		<-quit
		log.Info().Msg("shutting down server")

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		server.SetKeepAlivesEnabled(false)
		if err := server.Shutdown(ctx); err != nil {
			log.Fatal().Err(err).Msg("could not gracefully shutdown the server")
		}
		close(done)
	}()

	err = server.Serve(tcpListener)
	if err != nil && err != http.ErrServerClosed {
		return err
	}

	<-done
	log.Info().Msg("shutdown server successfully")
	return nil
}

func getHttpBind(address string, port int) (string, error) {
	// For now support only http
	return fmt.Sprintf("%s://%s:%s", "http", address, strconv.Itoa(port)), nil
}
