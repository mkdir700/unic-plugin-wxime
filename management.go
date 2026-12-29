package wxime

import (
	"context"
	"time"

	sdk "github.com/mkdir700/wx-ime-sdk/go"
	"github.com/uniclipboard/unic/plugin"
)

func operations() []plugin.ManagementOperation {
	return []plugin.ManagementOperation{
		{ID: "issue", Label: "查看本机配对码", Group: "微信输入法共享空间", Advanced: false, Channel: true},
		{ID: "join", Label: "输入配对码", Group: "微信输入法共享空间", Advanced: false, Channel: true},
		{ID: "resume", Label: "恢复已有连接", Group: "连接选项", Advanced: true, Channel: true},
	}
}

type pairing interface {
	Code() sdk.PairingCode
	NextUpdate(context.Context) (sdk.PairingUpdate, error)
	Confirm(context.Context) (*sdk.Group, *sdk.PairingPeer, error)
	Cancel(context.Context) error
	Close() error
}

type interactive interface {
	begin(context.Context, string) (pairing, error)
}

func (c weType) begin(ctx context.Context, input string) (pairing, error) {
	if input == "" {
		return c.RequestPairingCode(ctx)
	}
	code, err := sdk.ParsePairingCode(input)
	if err != nil {
		return nil, err
	}
	return c.Join(ctx, code)
}

// A run owns the SDK lease and reserves the provider only after input is complete.
type pairRun struct {
	// The worker owns acquired, group and ready until prepared closes.
	prepared     chan struct{}
	stop         context.CancelFunc
	acquired     bool
	ready        bool
	channel      string
	group        uint64
	input        string
	id, op, step string
	session      pairing
	timer        *time.Timer
	deadline     time.Time
}

func (b *Backend) endPair(abort bool) string {
	r := b.pairing
	r.timer.Stop()
	if r.stop != nil {
		r.stop()
		<-r.prepared
	}
	b.pairing = nil
	if r.acquired {
		defer func() { <-b.gate }()
	}
	effect := "none"
	if r.session != nil {
		if abort {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if r.session.Cancel(ctx) != nil {
				effect = "unknown"
			}
		}
		_ = r.session.Close()
	}
	return effect
}

func (b *Backend) Manage(ctx context.Context, in plugin.ManagementRequest) (plugin.ManagementResult, error) {
	b.pairMu.Lock()
	defer b.pairMu.Unlock()
	b.mu.Lock()
	life := b.life
	b.mu.Unlock()
	failed := plugin.ManagementResult{Status: "failed", Effect: "unknown"}
	if life == nil || life.Err() != nil {
		return failed, nil
	}
	if in.Method == "describe" {
		if b.pairing != nil {
			return plugin.ManagementResult{}, nil
		}
		if group := b.knownGroup.Load(); group != 0 {
			id, err := b.resolver.ResolveChannel(ctx, groupContext(group))
			if err != nil {
				return plugin.ManagementResult{}, err
			}
			if id != "" {
				return plugin.ManagementResult{Available: []string{"issue"}}, nil
			}
			return plugin.ManagementResult{Available: []string{"resume"}}, nil
		}
		return plugin.ManagementResult{Available: []string{"issue", "join", "resume"}}, nil
	}
	if in.Method == "start" {
		if b.pairing != nil || in.Run == "" {
			return failed, nil
		}
		r := &pairRun{id: in.Run, op: in.Operation, deadline: time.Now().Add(time.Minute)}
		b.pairing = r
		r.timer = time.AfterFunc(time.Minute, func() {
			b.pairMu.Lock()
			defer b.pairMu.Unlock()
			if b.pairing == r {
				b.endPair(true)
			}
		})
	}
	r := b.pairing
	if r == nil || r.id != in.Run {
		return failed, nil
	}
	if in.Method == "cancel" {
		return plugin.ManagementResult{Status: "cancelled", Effect: b.endPair(true)}, nil
	}
	out := b.advancePair(ctx, r, in)
	if out.Status != "running" {
		b.endPair(out.Status != "succeeded")
	}
	return out, nil
}

func (b *Backend) candidate(id uint64) plugin.ManagementResult {
	b.knownGroup.Store(id)
	return plugin.ManagementResult{Status: "succeeded", Effect: "remote", Channel: &plugin.ChannelCandidate{Context: groupContext(id), Name: "WeType"}}
}

func (b *Backend) advancePair(ctx context.Context, r *pairRun, in plugin.ManagementRequest) plugin.ManagementResult {
	failed := plugin.ManagementResult{Status: "failed", Effect: "unknown"}
	if time.Now().After(r.deadline) {
		return failed
	}
	if in.Method == "start" && r.op == "join" {
		r.step = "code"
		return plugin.ManagementResult{Status: "running", Kind: "form", Step: r.step, Digits: 6, Text: "输入另一台设备上的六位配对码", TTLSeconds: 60}
	}
	if r.prepared == nil && r.session == nil {
		switch r.op {
		case "join":
			if in.Method != "submit" || !in.Acknowledge || in.Step != "code" || len(in.Input) != 6 {
				return failed
			}
			r.input = in.Input
		case "issue", "resume":
			if in.Method != "start" {
				return failed
			}
		default:
			return failed
		}
		// First-time SDK registration can exceed one management RPC. Keep
		// credentials and the provider lease scoped to this cancellable run.
		work, stop := context.WithDeadline(b.life, r.deadline)
		r.stop, r.prepared = stop, make(chan struct{})
		go func() {
			defer close(r.prepared)
			if b.acquire(work) != nil {
				return
			}
			r.acquired = true
			c, err := b.getClient(work, r.op != "resume")
			if err != nil {
				return
			}
			r.group, err = c.Group(work)
			r.ready = err == nil
		}()
		return plugin.ManagementResult{Status: "running", Kind: "wait", TTLSeconds: 60}
	}
	if r.session == nil {
		if in.Method != "read" {
			return failed
		}
		select {
		case <-r.prepared:
		default:
			return plugin.ManagementResult{Status: "running", Kind: "wait", TTLSeconds: 60}
		}
		r.stop()
		r.stop = nil
		if !r.ready {
			return failed
		}
		b.knownGroup.Store(r.group)
		if r.op == "resume" && r.group != 0 {
			return b.candidate(r.group)
		}
		client, ok := b.client.(interactive)
		if !ok || r.op == "resume" {
			return failed
		}
		if r.group != 0 {
			if r.op != "issue" {
				return failed
			}
			id, err := b.resolver.ResolveChannel(ctx, groupContext(r.group))
			if err != nil || id == "" {
				return failed
			}
			r.channel = id
		}
		input := r.input
		r.input = ""
		session, err := client.begin(ctx, input)
		if err != nil {
			return failed
		}
		r.session = session
		r.step = "waiting"
	} else if in.Method == "submit" && r.step == "approve" && in.Step == r.step && in.Acknowledge {
		// An invitation must still refer to the same active local channel.
		if r.channel != "" {
			id, err := b.resolver.ResolveChannel(ctx, groupContext(r.group))
			if err != nil || id != r.channel {
				return failed
			}
		}
		group, _, err := r.session.Confirm(ctx)
		if err != nil || group == nil {
			return failed
		}
		if r.channel != "" {
			if group.ID != r.group {
				return failed
			}
			// The existing channel retains its local registration and sync policy.
			return plugin.ManagementResult{Status: "succeeded", Effect: "remote"}
		}
		return b.candidate(group.ID)
	} else if in.Method == "read" && r.step == "waiting" {
		update, err := r.session.NextUpdate(ctx)
		if err != nil {
			return failed
		}
		switch update.Kind {
		case sdk.ConfirmationRequired:
			if r.op != "issue" || update.Peer == nil {
				return failed
			}
			r.step = "approve"
			return plugin.ManagementResult{Status: "running", Kind: "confirm", Text: "允许此设备加入共享空间？ " + update.Peer.Name, Step: r.step}
		case sdk.Paired:
			if r.op != "join" || update.Group == nil {
				return failed
			}
			return b.candidate(update.Group.ID)
		case sdk.AwaitingPeer:
		default:
			return failed
		}
	} else {
		return failed
	}
	if r.op == "issue" {
		return plugin.ManagementResult{Status: "running", Kind: "display", Step: r.step, Poll: true, Text: r.session.Code().Expose(), TTLSeconds: 60}
	}
	return plugin.ManagementResult{Status: "running", Kind: "wait", TTLSeconds: 60}
}
