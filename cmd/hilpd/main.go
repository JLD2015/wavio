// Command hilpd is the HILP Inbox server and its admin tool.
//
//	hilpd serve                         run the server
//	hilpd healthcheck                   exit 0 if the local server answers
//	hilpd setup-link [address]          a one-time link to set a password from a phone
//	hilpd principal add <address> [name]
//	hilpd principal passwd <address>
//	hilpd principal totp <address> on|off
//	hilpd agent add <agent-address> <principal> --may-interrupt=yes|no [name]
//	hilpd agent grant <agent-address> <principal> --may-interrupt=yes|no
//	hilpd agent token <agent-address>   rotate the agent's token
//	hilpd agent disable|enable <agent-address>
//	hilpd agent list
//	hilpd device list [principal]
//	hilpd device verify|revoke <device-id>
//	hilpd backup <path>
//
// Configuration comes from the environment: HILP_PUBLIC_URL (required for
// serve), HILP_DB (default /data/hilp.db), HILP_LISTEN (default :8080),
// HILP_ALLOW_PRIVATE_NETWORKS=1 when the push gateway is on a private
// address, HILP_DEV=1 for local development only.
package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	_ "time/tzdata"

	"golang.org/x/term"

	"github.com/jld2015/wavio/internal/server"
	"github.com/jld2015/wavio/internal/store"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "hilpd:", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func usage() error {
	return errors.New("usage: hilpd serve | healthcheck | setup-link [address] | principal add|passwd|totp | agent add|grant|token|disable|enable|list | device list|verify|revoke | backup (see the README)")
}

func run(args []string) error {
	if len(args) == 0 {
		return usage()
	}
	if args[0] == "healthcheck" {
		// Is it serving? /healthz also fails while something critical waits
		// unseen, which a restart would not fix.
		c := &http.Client{Timeout: 3 * time.Second}
		port := env("HILP_LISTEN", ":8080")
		if strings.HasPrefix(port, ":") {
			port = "127.0.0.1" + port
		}
		resp, err := c.Get("http://" + port + "/.well-known/hilp")
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	}
	db, err := store.Open(env("HILP_DB", "/data/hilp.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	adm := &server.Admin{DB: db}
	args, may := mayInterrupt(args)
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	sub := args[0] + " " + arg(1)
	switch {
	case args[0] == "serve":
		return serve(db)
	case args[0] == "setup-link":
		link, err := adm.IssueSetupLink(ctx, os.Getenv("HILP_PUBLIC_URL"), arg(1), "admin")
		if err != nil {
			return err
		}
		what := "create the first account"
		switch {
		case link.Reset:
			what = "choose a new password for " + link.Address
		case link.Address != "":
			what = "create the account " + link.Address
		}
		fmt.Printf("Open this link on your phone to %s.\nIt works once, until %s UTC:\n\n%s\n\n", what, link.Expires.Format("2006-01-02 15:04"), link.URL)
	case sub == "principal add":
		pw, err := password()
		if err != nil {
			return err
		}
		if err := adm.AddPrincipal(ctx, arg(2), arg(3), pw); err != nil {
			return err
		}
		fmt.Println("Added", arg(2), "with the default settings (Africa/Johannesburg, quiet 23:00 to 07:00).")
	case sub == "principal passwd":
		pw, err := password()
		if err != nil {
			return err
		}
		return adm.SetPassword(ctx, arg(2), pw)
	case sub == "principal totp":
		if arg(3) == "off" {
			return adm.DisableTOTP(ctx, arg(2))
		}
		host := "HILP"
		if u, err := url.Parse(os.Getenv("HILP_PUBLIC_URL")); err == nil && u.Host != "" {
			host = u.Host
		}
		uri, err := adm.EnableTOTP(ctx, arg(2), url.PathEscape(host))
		if err != nil {
			return err
		}
		fmt.Println("Add this to your authenticator app (it is shown once):")
		fmt.Println(uri)
	case sub == "agent add":
		if arg(3) == "" || may == nil {
			return errors.New("usage: hilpd agent add <agent-address> <principal> --may-interrupt=yes|no [name]\n(may its critical Asks break the person's quiet hours? They can change it in the app)")
		}
		tok, err := adm.AddAgent(ctx, arg(2), strings.Join(args[min(4, len(args)):], " "), arg(3), *may)
		if err != nil {
			return err
		}
		if tok == "" {
			fmt.Println("The agent existed; it may now ask", arg(3), "with its existing token.")
		} else {
			fmt.Println("Agent token (shown once; give it to the agent as a secret):")
			fmt.Println(tok)
		}
	case sub == "agent grant":
		if arg(3) == "" || may == nil {
			return errors.New("usage: hilpd agent grant <agent-address> <principal> --may-interrupt=yes|no")
		}
		return adm.Grant(ctx, arg(3), arg(2), *may)
	case sub == "agent token":
		tok, err := adm.RotateAgentToken(ctx, arg(2))
		if err != nil {
			return err
		}
		fmt.Println(tok)
	case sub == "agent disable":
		n, err := adm.DisableAgent(ctx, arg(2))
		if err != nil {
			return err
		}
		fmt.Printf("Disabled %s and withdrew %d open Asks.\n", arg(2), n)
	case sub == "agent enable":
		return adm.EnableAgent(ctx, arg(2))
	case sub == "agent list":
		return table(adm.Rows(ctx, `SELECT a.id, a.display_name AS name, a.enabled, COALESCE(group_concat(g.principal), '') AS principals FROM agents a LEFT JOIN grants g ON g.agent = a.id AND g.allowed = 1 GROUP BY a.id ORDER BY a.id`))
	case sub == "device list":
		q := `SELECT id, principal, name, client_name AS app, status, COALESCE(key_id,'') AS key_id, created_at, COALESCE(last_seen,'') AS last_seen FROM devices`
		if arg(2) != "" {
			return table(adm.Rows(ctx, q+` WHERE principal = ? ORDER BY created_at`, arg(2)))
		}
		return table(adm.Rows(ctx, q+` ORDER BY created_at`))
	case sub == "device verify":
		return adm.VerifyDevice(ctx, arg(2))
	case sub == "device revoke":
		return adm.RevokeDevice(ctx, arg(2))
	case args[0] == "backup":
		if arg(1) == "" {
			return errors.New("usage: hilpd backup <path>")
		}
		if err := adm.Backup(ctx, arg(1)); err != nil {
			return err
		}
		fmt.Println("Wrote", arg(1))
	default:
		return usage()
	}
	return nil
}

// mayInterrupt takes the --may-interrupt choice out of the arguments; nil when
// it was not made.
func mayInterrupt(args []string) ([]string, *bool) {
	var rest []string
	var may *bool
	for _, a := range args {
		switch a {
		case "--may-interrupt=yes", "--may-interrupt=no":
			b := strings.HasSuffix(a, "yes")
			may = &b
		default:
			rest = append(rest, a)
		}
	}
	return rest, may
}

func password() (string, error) {
	if pw := os.Getenv("HILP_PASSWORD"); pw != "" {
		return pw, nil
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "Password: ")
		a, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Again: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(a) != string(b) {
			return "", errors.New("the passwords differ")
		}
		return string(a), nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("give the password on standard input or in HILP_PASSWORD")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// firstStart prints a one-time setup link while the server has no account,
// so the first person can set up from a phone instead of a terminal.
func firstStart(ctx context.Context, sdb *sql.DB, public string, log *slog.Logger) {
	var n int
	if err := sdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM principals`).Scan(&n); err != nil || n > 0 {
		return
	}
	link, err := (&server.Admin{DB: sdb}).IssueSetupLink(ctx, public, "", "startup")
	if err != nil {
		log.Error("setup link", "err", err)
		return
	}
	log.Info("no account yet: open the setup link on your phone to create the first one (it works once; hilpd setup-link makes another)",
		"setup_link", link.URL, "expires", link.Expires.Format(time.RFC3339))
}

func table(rows [][]string, err error) error {
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for _, r := range rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	return w.Flush()
}

func serve(sdb *sql.DB) error {
	public := os.Getenv("HILP_PUBLIC_URL")
	u, err := url.Parse(public)
	dev := os.Getenv("HILP_DEV") == "1"
	if public == "" || err != nil || u.Host == "" || (u.Scheme != "https" && !dev) {
		return errors.New("set HILP_PUBLIC_URL to the server's https URL, such as https://hilp.example.com")
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	s, err := server.New(sdb, server.Config{PublicURL: public, Dev: dev, AllowPrivateNetworks: os.Getenv("HILP_ALLOW_PRIVATE_NETWORKS") == "1", Logger: log})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	firstStart(ctx, sdb, public, log)
	go s.Run(ctx)
	srv := &http.Server{Addr: env("HILP_LISTEN", ":8080"), Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	log.Info("hilpd listening", "addr", srv.Addr, "public_url", public, "dev", dev)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	s.WaitPushes()
	return nil
}
