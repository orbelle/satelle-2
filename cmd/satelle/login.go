package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"golang.org/x/term"
)

const loginUsage = "usage: satelle login [URL] [--device [--as PRINCIPAL]] [--no-browser] [--ca FILE] | satelle logout [URL] [--as PRINCIPAL]"

// splitURL takes an optional leading URL argument, so flags may follow it.
func splitURL(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

// checkoutHub is this checkout's control project and its hub settings.
func checkoutHub() (project string, settings policy.HubSettings, err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", settings, err
	}
	project, err = findProject(cwd)
	if err != nil || project == "" {
		return "", settings, err
	}
	local, err := policy.LoadLocal(filepath.Dir(project))
	return project, local.HubSettings, err
}

// loginCommand is satelle login and satelle logout (SPEC 17.3).
func loginCommand(ctx context.Context, op string, args []string, g globals) error {
	raw, rest := splitURL(args)
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	noBrowser := fs.Bool("no-browser", false, "print the sign-in URL instead of opening a browser")
	ca := fs.String("ca", "", "private CA certificate file")
	as := fs.String("as", "", "the principal a device sign-in asks for, or whose entry logout deletes")
	device := fs.Bool("device", false, "sign in with a code approved from a browser on any machine (RFC 8628)")
	if fs.Parse(rest) != nil {
		return errors.New(loginUsage)
	}
	if raw == "" && fs.NArg() == 1 {
		raw = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return errors.New(loginUsage)
	}
	if op == "login" && *as != "" && !*device || *device && *noBrowser || op == "logout" && (*noBrowser || *ca != "" || *device) {
		return errors.New(loginUsage)
	}
	project, settings, err := checkoutHub()
	if err != nil {
		return err
	}
	if raw == "" {
		if settings.Hub == "" {
			return errors.New("name the hub: satelle " + op + " URL (this checkout has joined none)")
		}
		raw = settings.Hub
		if *ca == "" {
			*ca = settings.CA
		}
	}
	url := hub.HubURL(raw)
	if op == "logout" {
		c, err := hub.RemoveCredential(hub.ResourceOf(url), *as)
		if err != nil {
			return refused(err)
		}
		fmt.Printf("Signed out of %s (%s)\n", url, c.Principal)
		return nil
	}
	if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("satelle login requires a person, not an agent session"))
	}
	if _, err := hub.CheckLoginURL(url); err != nil {
		return refused(err)
	}
	if *ca != "" {
		if *ca, err = filepath.Abs(*ca); err != nil {
			return err
		}
	}
	var cred hub.Credential
	if *device {
		cred, err = hub.DeviceLogin{Hub: url, CA: *ca, Principal: *as, Show: func(p hub.DevicePrompt) {
			fmt.Fprint(os.Stderr, devicePrompt(url, p))
		}}.Run(ctx)
	} else {
		cred, err = browserLogin(url, *ca, *noBrowser, os.Stderr, term.IsTerminal(int(os.Stderr.Fd()))).Run(ctx)
	}
	if err != nil {
		return refused(err)
	}
	if err := hub.SaveCredential(cred); err != nil {
		return err
	}
	if cred.Kind == hub.KindDevice {
		fmt.Printf("Signed in to %s as %s (device grant for %s)\n", url, cred.Principal, cred.Host)
	} else {
		fmt.Printf("Signed in to %s as %s\n", url, cred.Principal)
	}
	// In a control checkout not yet joined, join it in sign-in mode. A
	// checkout already joined keeps its settings and token file untouched.
	if project == "" || settings.Hub != "" {
		return nil
	}
	// A sign-in hub awaiting its owner serves no ledger yet (503 awaiting
	// owner): keep the credential and leave joining to hub seed or init.
	if c, err := hub.NewClientCA(url, cred.AccessToken, *ca); err == nil {
		if _, err := c.Snapshot(ctx); errors.Is(err, hub.ErrAwaitingOwner) {
			fmt.Printf("%s awaits its owner; seed it with satelle hub seed %s, or start it blank with satelle hub init %s\n", url, url, url)
			return nil
		}
	}
	dir := filepath.Join(project, "runtime")
	if err := checkJoinPaths(dir); err != nil {
		return err
	}
	if err := replica.JoinLogin(ctx, dir, url, cred.AccessToken, *ca); err != nil {
		return fmt.Errorf("signed in, but joining this checkout failed: %w", err)
	}
	return printSync(dir)
}

// browserLogin is the sign-in with a browser on this machine: it shows the
// URL and the --device alternative, then says on stderr while it waits that
// the browser must run here and how long is left (once a minute only when
// stderr is a terminal).
func browserLogin(url, ca string, noBrowser bool, stderr io.Writer, terminal bool) hub.Login {
	return hub.Login{Hub: url, CA: ca, Progress: stderr, Remind: terminal, Open: func(authorize string) error {
		fmt.Fprintf(stderr, "To sign in to %s, open this URL in a browser:\n\n    %s\n\n", url, authorize)
		fmt.Fprintf(stderr, "If the browser is on another machine, run satelle login %s --device instead.\n\n", url)
		if !noBrowser {
			openBrowser(authorize)
		}
		return nil
	}}
}

// devicePrompt is what satelle login --device prints: the host label, the
// principal asked for, the page and the code.
func devicePrompt(url string, p hub.DevicePrompt) string {
	asked := "your own principal"
	if p.Principal != "" {
		asked = p.Principal
	}
	minutes := int(p.ExpiresIn / time.Minute)
	return fmt.Sprintf("To sign in this machine (%s) to %s as %s, open\n\n    %s\n\n"+
		"in a browser on any machine, sign in, and enter the code\n\n    %s\n\n"+
		"The code expires in %d minutes. Waiting for approval...\n", p.Host, url, asked, p.VerificationURI, p.UserCode, minutes)
}

// openBrowser starts the platform's URL opener and does not wait for it;
// the URL is printed in any case.
func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
