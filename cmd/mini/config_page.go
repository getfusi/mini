package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/configui"
	"github.com/getfusi/mini/internal/daemon"
	"github.com/getfusi/mini/internal/shellquote"
)

func newConfigCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "config SERVER",
		Short: "Open a server's page in your browser to see and manage its tools",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := runConfigPage(opts.configDir, args[0], cmd.OutOrStdout()); err != nil {
				fatalf("%v", err)
			}
			return nil
		},
	}
}

func runConfigPage(configDir, name string, out io.Writer) error {
	cfg, sc, err := loadConfigPageServer(configDir, name)
	if err != nil {
		return err
	}
	socket, token, err := startMini(configDir, name)
	if err != nil {
		return err
	}
	url, err := requestConfigPage(configPageRequest{
		configDir: configDir, socket: socket, token: token, server: name, folder: daemonCallerFolder(),
	})
	if err != nil {
		return err
	}
	showConfigPage(showConfigPageParams{
		configDir: configDir, name: name, url: url, out: out, opener: configPageOpener(cfg, sc, configDir),
	})
	return nil
}

func loadConfigPageServer(configDir, name string) (*config.Config, config.ServerConfig, error) {
	if !config.ValidServerName.MatchString(name) {
		return nil, config.ServerConfig{}, fmt.Errorf("invalid server name %q", name)
	}
	sc, found, err := config.LookupServer(configDir, name)
	// An unreadable file still gets its page, which says what's wrong with it.
	if err == nil && !found {
		return nil, config.ServerConfig{}, unknownServer(name)
	}
	cfg, err := config.LoadMain(configDir)
	if err != nil {
		return nil, config.ServerConfig{}, fmt.Errorf("load config: %w", err)
	}
	return cfg, sc, nil
}

// Unlike a login, the page needs a running mini, and right after `mini init` no agent has started one.
func startMini(configDir, name string) (socket, token string, err error) {
	if daemon.CheckSocketPath(configDir) != nil {
		return "", "", fmt.Errorf(
			"this config directory's path is too long for a local socket (%d bytes); pass a shorter one with --config",
			len(daemon.SocketPath(configDir)))
	}
	quiet := slog.New(slog.DiscardHandler)
	err = ensureDaemonRunning(configDir, quiet)
	if err == nil {
		token, err = daemon.ReadToken(configDir)
	}
	if err != nil {
		return "", "", fmt.Errorf(`couldn't start; run "%s" again, and if it still fails, %s says why`,
			miniCommand(configDir, "config "+name), daemon.LogPath(configDir))
	}
	return daemon.SocketPath(configDir), token, nil
}

type configPageRequest struct {
	configDir, socket, token, server, folder string
}

func requestConfigPage(r configPageRequest) (string, error) {
	body, err := json.Marshal(daemon.ConfigPageRequest{Server: r.server})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, "http://localhost"+daemon.ConfigPagePath, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(daemon.FolderHeader, url.PathEscape(r.folder))
	resp, err := daemon.SocketClient(r.socket, 10*time.Second).Do(req)
	if err != nil {
		return "", fmt.Errorf(
			`no answer from the running mini; run "%s" again`,
			miniCommand(r.configDir, "config "+r.server),
		)
	}
	defer resp.Body.Close() //nolint:errcheck // the reply is read; closing only releases the connection
	return readConfigPageReply(resp, r)
}

func readConfigPageReply(resp *http.Response, r configPageRequest) (string, error) {
	var reply daemon.ConfigPageResponse
	decodeErr := json.NewDecoder(resp.Body).Decode(&reply)
	switch {
	case resp.StatusCode == http.StatusOK && reply.URL != "":
		return reply.URL, nil
	case decodeErr == nil && reply.Message != "":
		return "", errors.New(reply.Message)
	}
	return "", fmt.Errorf("an older version of mini is still running (HTTP %d). Quit it with `%s`, "+
		`then run "%s" again`, resp.StatusCode, daemonStopCommand(r.configDir), miniCommand(r.configDir, "config "+r.server))
}

// daemonStopCommand stops only this config directory's mini, whatever its version: it signals the socket's owner.
func daemonStopCommand(configDir string) string { return miniCommand(configDir, "daemon stop") }

func miniCommand(configDir, args string) string {
	if dir, err := config.DefaultConfigDir(); err == nil && filepath.Clean(dir) == filepath.Clean(configDir) {
		return "mini " + args
	}
	return "mini --config " + shellquote.Word(configDir) + " " + args
}

func configPageOpener(cfg *config.Config, sc config.ServerConfig, configDir string) func(string) error {
	if _, open := cfg.BrowserCommandFor(sc); !open {
		return nil
	}
	return loginOpener(cfg, sc, configDir)
}

type showConfigPageParams struct {
	configDir, name, url string
	out                  io.Writer
	opener               func(string) error
}

func showConfigPage(p showConfigPageParams) {
	// The browser has usually spent this link already, so say how to get another.
	usage := fmt.Sprintf("The link works once, within %d minutes. For a new one, run `%s`.\n",
		int(configui.LinkLifetime.Minutes()), miniCommand(p.configDir, "config "+p.name))
	if p.opener == nil || p.opener(p.url) != nil {
		printNotice(p.out, "Open %s's page: %s\n%s", p.name, p.url, usage)
		return
	}
	printNotice(p.out, "Opened %s's page in your browser. If it didn't open, go to: %s\n%s", p.name, p.url, usage)
}
