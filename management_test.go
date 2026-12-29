package wxime

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
	"time"

	sdk "github.com/mkdir700/wx-ime-sdk/go"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

type fixtureSession struct {
	fixtureProvider
	issue bool
}

func (p fixtureProvider) begin(_ context.Context, code string) (pairing, error) {
	if code != "" && code != "012345" {
		return nil, sdk.ErrNotPaired
	}
	return fixtureSession{p, code == ""}, nil
}
func (s fixtureSession) Code() sdk.PairingCode { c, _ := sdk.ParsePairingCode("012345"); return c }
func (s fixtureSession) NextUpdate(ctx context.Context) (sdk.PairingUpdate, error) {
	if s.issue {
		return sdk.PairingUpdate{Kind: sdk.ConfirmationRequired, Peer: &sdk.PairingPeer{Name: "fixture"}}, nil
	}
	id, err := s.Pair(ctx, "012345")
	return sdk.PairingUpdate{Kind: sdk.Paired, Group: &sdk.Group{ID: id}}, err
}
func (s fixtureSession) Confirm(ctx context.Context) (*sdk.Group, *sdk.PairingPeer, error) {
	id, err := s.Pair(ctx, "012345")
	return &sdk.Group{ID: id}, nil, err
}
func (s fixtureSession) Cancel(context.Context) error {
	return os.WriteFile(s.path("cancelled"), nil, 0600)
}
func (s fixtureSession) Close() error { return nil }

func TestInteractiveProcess(t *testing.T) {
	for _, op := range []string{"join", "issue", "reject"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			fixture, start, _ := openFixtureEngine(t, ctx)
			e := start()
			cmd := api.ManagementCommand{Instance: "unic.wxime", Authorization: rand.Text() + rand.Text(), Profile: "instance-display-wait-v1"}
			call := func(method, kind string) api.ManagementSnapshot {
				t.Helper()
				cmd.Method = method
				cmd.Request = rand.Text()
				cmd.Acknowledge = method == "submit"
				out, err := e.ManagePlugin(ctx, cmd)
				for err == nil && method == "read" && out.Kind == "wait" && out.Status == "running" {
					cmd.Run, cmd.Step, cmd.Revision, cmd.Request = out.Run, out.Step, out.Revision, rand.Text()
					time.Sleep(10 * time.Millisecond)
					out, err = e.ManagePlugin(ctx, cmd)
				}
				if err != nil || out.Kind != kind || out.Channel != nil || method != "reveal" && out.Text != "" {
					t.Fatalf("%s: %s/%s %v", method, out.Status, out.Kind, err)
				}
				cmd.Run, cmd.Subject, cmd.Step, cmd.Revision, cmd.Input = out.Run, out.Subject, out.Step, out.Revision, ""
				return out
			}
			call("describe", "")
			cmd.Operation = op
			if op == "join" {
				call("start", "form")
				call("reveal", "form")
				invalid := cmd
				invalid.Request = rand.Text()
				invalid.Method = "submit"
				invalid.Acknowledge = true
				invalid.Input = "123"
				if _, err := e.ManagePlugin(ctx, invalid); err == nil {
					t.Fatal("short code accepted")
				}
				cmd.Input = "012345"
				call("submit", "wait")
				call("read", "register")
			} else {
				cmd.Operation = "issue"
				call("start", "wait")
				call("read", "display")
				if call("reveal", "display").Text != "012345" {
					t.Fatal("missing code")
				}
				if _, err := e.ManagePlugin(ctx, cmd); err == nil {
					t.Fatal("repeated reveal")
				}
				call("read", "confirm")
				if _, err := os.Stat(fixture.path("group")); !os.IsNotExist(err) {
					t.Fatal("auto approved")
				}
				if op == "reject" {
					if call("cancel", "").Status != "cancelled" {
						t.Fatal("not cancelled")
					}
					if _, err := os.Stat(fixture.path("cancelled")); err != nil {
						t.Fatal(err)
					}
					return
				}
				call("submit", "register")
			}
			if ch, err := e.ListChannels(ctx); err != nil || len(ch) != 0 {
				t.Fatal("premature registration")
			}
			if _, err := e.PairChannel(ctx, api.PairChannelRequest{BackendID: "unic.wxime"}); err == nil {
				t.Fatal("concurrent resume bypassed confirmation")
			}
			call("reveal", "register")
			stale := cmd
			stale.Method = "submit"
			stale.Request = rand.Text()
			stale.Acknowledge = true
			stale.Revision--
			if _, err := e.ManagePlugin(ctx, stale); err == nil {
				t.Fatal("stale authorization accepted")
			}
			if call("submit", "").Status != "succeeded" {
				t.Fatal("registration failed")
			}
			if _, err := e.ManagePlugin(ctx, cmd); err == nil {
				t.Fatal("reused request with new revision")
			}
			before, err := e.ListChannels(ctx)
			if err != nil || len(before) != 1 {
				t.Fatal("missing channel")
			}
			if op != "issue" {
				return
			}
			for _, approve := range []bool{false, true} {
				cmd = api.ManagementCommand{Instance: "unic.wxime", Authorization: rand.Text() + rand.Text(), Profile: "instance-display-wait-v1"}
				if out := call("describe", ""); len(out.Available) != 1 || out.Available[0] != "issue" {
					t.Fatal("expected invitation only")
				}
				cmd.Operation = "issue"
				call("start", "wait")
				call("read", "display")
				if call("reveal", "display").Text != "012345" {
					t.Fatal("missing invitation code")
				}
				call("read", "confirm")
				call("reveal", "confirm")
				if approve {
					if out := call("submit", ""); out.Status != "succeeded" || out.Effect != "remote" {
						t.Fatal("invitation failed")
					}
				} else if call("cancel", "").Status != "cancelled" {
					t.Fatal("invitation not declined")
				}
				after, err := e.ListChannels(ctx)
				if err != nil || len(after) != 1 || after[0].ID != before[0].ID || after[0].Revision != before[0].Revision || !after[0].Enabled {
					t.Fatal("invitation changed existing channel")
				}
			}

		})
	}
}

func TestCancelDuringInitialization(t *testing.T) {
	b := New()
	b.life = t.Context()
	started := make(chan struct{})
	b.open = func(ctx context.Context, _ bool) (provider, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	req := plugin.ManagementRequest{Method: "start", Run: "init", Operation: "issue"}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if out, err := b.Manage(ctx, req); err != nil || out.Kind != "wait" {
		t.Fatal("initialization did not yield")
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("SDK never started")
	}
	req.Method = "read"
	if out, err := b.Manage(ctx, req); err != nil || out.Kind != "wait" {
		t.Fatal("early read did not yield")
	}
	req.Method = "cancel"
	if out, err := b.Manage(ctx, req); err != nil || out.Status != "cancelled" {
		t.Fatal("cancel failed")
	}
	if b.pairing != nil || b.acquire(ctx) != nil {
		t.Fatal("provider still reserved")
	}
	<-b.gate
}
