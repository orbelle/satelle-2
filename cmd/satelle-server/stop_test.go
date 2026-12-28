package main

import (
	"bufio"
	"context"
	"io"
	"log"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAServerThatStopsDoesNotWaitForTheMachinesThatListen(t *testing.T) {
	d := cloudtest.Empty(t)
	configured(t, d)
	t.Setenv("SATELLE_SERVER_OIDC_NAMESPACE", d.Setup(cloudtest.Ann).Owner.Namespace)
	held := d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	token := cloudtest.Token(t, held, cloudtest.AccountOf(t, held, cloudtest.Ann))
	held.Close()

	var logs cloudtest.Log
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		ended <- service.Program{Name: cloud.ServerName, Open: open}.Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--drain", "25s"}, io.Discard, &logs)
	}()
	listening := regexp.MustCompile(`requests listening on (\S+)`)
	var at string
	testutil.Until(t, 20*time.Millisecond, "the server listens", func() bool {
		if found := listening.FindStringSubmatch(logs.String()); found != nil {
			at = "http://" + found[1]
		}
		return at != ""
	}, nil)
	machine := client.SignIn{Server: at, Hub: at, Token: token}
	if _, err := machine.Join(t.Context(), "trial", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		t.Fatal(err)
	}
	cut := make(chan error, 3)
	for range cap(cut) {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, at+cloud.NoticesPath+"?factory=trial", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("the connection is answered %d", resp.StatusCode)
		}
		body := bufio.NewReader(resp.Body)
		if _, err := body.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		go func() {
			_, err := io.Copy(io.Discard, body)
			cut <- err
		}()
	}
	stop()
	late := time.After(5 * time.Second)
	for range cap(cut) {
		select {
		case err := <-cut:
			if err != nil {
				t.Errorf("a connection was cut and not ended: %v", err)
			}
		case <-late:
			t.Fatal("5 seconds after the stop a connection is open")
		}
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-late:
		t.Fatal("5 seconds after the stop the server still runs")
	}
}
