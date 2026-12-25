// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"context"
	"io"
	"net"
	"net/http"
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
	serveApiCmd.Flags().String("token-file-path", "", "Set the file with the token that requests have to send as 'Authorization: Bearer <token>'")
	serveApiCmd.Flags().String("socket", "", "Listen on a unix socket for the current user instead of on an address and port")
	serveApiCmd.MarkFlagsMutuallyExclusive("socket", "address")
	serveApiCmd.MarkFlagsMutuallyExclusive("socket", "port")
	rootCmd.AddCommand(serveApiCmd)
}

var serveApiCmd = &cobra.Command{
	Use:    "serve-api",
	Hidden: true,
	Short:  "EXPERIMENTAL: Serve a REST API for running scans",
	Long: `Serve a REST API for running scans.

A request can run any query on this machine, so serve-api only starts when it
can tell who may send one:

  With a token: every request has to send it as "Authorization: Bearer <token>".

    $ (umask 077; openssl rand -hex 32 > token)
    $ cnspec serve-api --token-file-path token

  With a unix socket: only the user that runs serve-api can connect.

    $ cnspec serve-api --socket ./cnspec.sock

Both can be used together.`,
	PreRun: func(cmd *cobra.Command, args []string) {
		_ = viper.BindPFlag("port", cmd.Flags().Lookup("port"))
		_ = viper.BindPFlag("address", cmd.Flags().Lookup("address"))
		_ = viper.BindPFlag("http-timeout", cmd.Flags().Lookup("http-timeout"))

		logger.StandardZerologLogger()
	},
	Run: func(cmd *cobra.Command, args []string) {
		log.Warn().Msg("this is an experimental feature, use at your own risk")
		socketPath, _ := cmd.Flags().GetString("socket")
		tokenPath, _ := cmd.Flags().GetString("token-file-path")
		protect, err := apiAccess(socketPath, tokenPath)
		if err != nil {
			log.Fatal().Err(err).Msg("could not start the scan API")
		}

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

		listener, err := listenAPI(socketPath, viper.GetString("address"), viper.GetInt("port"))
		if err != nil {
			log.Fatal().Err(err).Msg("failed to bind http server")
		}

		mux := http.NewServeMux()
		server := scan.NewScanServer(scanner)
		log.Info().Str("url", "/Scan/").Msg("enable Scanner API")
		mux.Handle("/Scan/", server)

		if err := serveHTTP(protect(mux), listener, time.Duration(viper.GetUint("http-timeout"))*time.Second); err != nil {
			log.Fatal().Err(err).Msg("failed to run http server")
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

// listenAPI listens on the socket if there is one, or else on address and port.
func listenAPI(socketPath, address string, port int) (net.Listener, error) {
	if socketPath != "" {
		return listenOwnerSocket(socketPath)
	}
	return net.Listen("tcp", net.JoinHostPort(address, strconv.Itoa(port)))
}

func serveHTTP(handler http.Handler, listener net.Listener, timeout time.Duration) error {
	log.Info().Str("address", listener.Addr().String()).Msg("start http server")

	server := newAPIServer(handler, timeout)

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

	err := server.Serve(listener)
	if err != nil && err != http.ErrServerClosed {
		return err
	}

	<-done
	log.Info().Msg("shutdown server successfully")
	return nil
}
