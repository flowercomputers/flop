package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/flowercomputers/flop/api"
)

// hoursPerMonth turns an hourly price into a month's, as AWS and spade's
// billing count it
const hoursPerMonth = 730

// sizeList is what a bog's machine and data may be, for this organization:
// every size with its price and whether it may be chosen,
// the data range, and the organization's limits
type sizeList struct {
	api.SizesResponse
}

func Sizes(ctx context.Context) (sizeList, error) {
	client, err := loggedInClient()
	if err != nil {
		return sizeList{}, err
	}
	s, err := client.GetSizes(ctx)
	if err != nil {
		return sizeList{}, fmt.Errorf("sizes: %w", err)
	}
	return sizeList{s}, nil
}

func (l sizeList) human(out io.Writer) {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SIZE\tMEMORY\tCPU\tPER HOUR\tPER MONTH\t")
	for _, s := range l.Sizes {
		var notes []string
		if s.Default {
			notes = append(notes, "the default")
		}
		if s.Tier == api.TierSandbox {
			notes = append(notes, "sleeps when idle and wakes on a request; billed awake only")
		}
		if !s.Allowed {
			notes = []string{"not now: " + s.NotAllowed}
		}
		fmt.Fprintf(tw, "%s\t%d GB\t%s\t%s\t%s\t%s\n", s.Name, s.MemoryGB, cpuOf(s),
			dollars(s.PricePerHour, 4), dollars(s.PricePerHour*hoursPerMonth, 2), strings.Join(notes, ": "))
	}
	tw.Flush()
	if sd := l.SandboxData; sd.MaxGB > 0 {
		fmt.Fprintf(out, "\nsleepy's data: %d to %d GB (default %d), %s per GB a month\n", sd.MinGB, sd.MaxGB, sd.DefaultGB, dollars(sd.PricePerGBMonth, 2))
	}
	d, lim := l.Data, l.Limits
	fmt.Fprintf(out, "\ndata: %d to %d GB (default %d; it only grows), %s per GB a month\n",
		d.MinGB, d.MaxGB, d.DefaultGB, dollars(d.PricePerGBMonth, 2))
	fmt.Fprintf(out, "this organization: %d of %d GB of memory in use, %d of %d GB of data kept, %d of %d sleepy bogs running (Flower Computer raises these)\n",
		lim.MemoryInUseGB, lim.MemoryGB, lim.DataKeptGB, lim.DataGB, lim.SandboxBogsInUse, lim.SandboxBogs)
	fmt.Fprintln(out, "choose with `flop bog deploy --size small --data 30`, `flop bog resize <size>`, `flop bog grow`")
}

// cpuOf is a size's CPU as `flop sizes` and a bog's status print it
func cpuOf(s api.Size) string {
	switch {
	case s.Tier == api.TierSandbox:
		return "1 shared vCPU"
	case s.Burstable:
		return fmt.Sprintf("%d vCPUs, burstable", s.VCPUs)
	}
	return fmt.Sprintf("%d vCPUs", s.VCPUs)
}

// findSize is the size with that name ("": the default), as Flower lists
// them for this organization.
func findSize(ctx context.Context, client *Client, name string) (api.Size, error) {
	sizes, err := client.GetSizes(ctx)
	if err != nil {
		return api.Size{}, fmt.Errorf("sizes: %w", err)
	}
	var names []string
	for _, s := range sizes.Sizes {
		if s.Name == name || (name == "" && s.Default) {
			return s, nil
		}
		names = append(names, s.Name)
	}
	return api.Size{}, usage(fmt.Sprintf("there is no size %q: sizes are %s", name, strings.Join(names, ", ")), "see them with `flop sizes`")
}

// sizeOf is a deployment's size: its name, or for a size that has none any
// more, its memory and CPU ("8 GB standard").
func sizeOf(d api.Deployment) string {
	if d.Size != "" {
		return d.Size
	}
	return machine(d.MemoryGB, d.CPU)
}

// dollars is m with places decimals: $0.0227 an hour, $16.57 a month
func dollars(m api.Money, places int) string {
	return fmt.Sprintf("$%.*f", places, float64(m)/float64(api.MoneyPerDollar))
}

// machine is a size with no name, by its memory and CPU: "16 GB more"
func machine(memoryGB int, cpu string) string {
	if cpu == "" {
		cpu = "standard"
	}
	return fmt.Sprintf("%d GB %s", memoryGB, cpu)
}

// resized is what `flop bog resize` did: the bog's size before and after
type resized struct {
	Bog  string `json:"bog"`
	From string `json:"from"` // "small"
	To   string `json:"to"`
	// Unchanged: it already runs at that size; nothing was asked of spade
	Unchanged  bool           `json:"unchanged,omitempty"`
	Waited     bool           `json:"waited"`
	Deployment api.Deployment `json:"deployment"`
}

func (r resized) human(w io.Writer) {
	switch {
	case r.Unchanged:
		fmt.Fprintf(w, "%s already runs at %s\n", r.Bog, r.To)
	case r.Waited:
		fmt.Fprintf(w, "%s runs at %s on %s\n", r.Bog, r.To, box(r.Deployment))
	case r.From == "sleepy" || r.To == "sleepy":
		// its deployment is replaced by one on the other side: there is none to
		// wait on by name until it has moved
		fmt.Fprintf(w, "Moving %s from %s to %s; see how it goes with `flop bog status --bog %s`\n", r.Bog, r.From, r.To, r.Bog)
	default:
		fmt.Fprintf(w, "Moving %s from %s to %s; follow with `flop bog wait --bog %s`\n", r.Bog, r.From, r.To, r.Bog)
	}
}

// Resize moves a bog to another size, by name: a new box in the same zone,
// its data moved (the bog is down meanwhile). Waits for the move unless
// noWait.
func Resize(ctx context.Context, o *ui, bog, size string, noWait bool, timeout time.Duration) (resized, error) {
	client, err := loggedInClient()
	if err != nil {
		return resized{}, err
	}
	if bog == "" || size == "" {
		return resized{}, usage("resize needs a size", "flop bog resize <size>; see the sizes with `flop sizes`")
	}
	d, err := resolveDeployment(ctx, client, bog)
	if err != nil {
		return resized{}, err
	}
	return resize(ctx, o, client, d, size, noWait, timeout)
}

func resize(ctx context.Context, o *ui, client *Client, d api.Deployment, size string, noWait bool, timeout time.Duration) (resized, error) {
	out := resized{Bog: d.Bog, From: sizeOf(d), To: size, Deployment: d}
	if out.From == out.To {
		out.Unchanged = true
		return out, nil
	}
	to, err := findSize(ctx, client, size)
	if err != nil {
		return resized{}, err
	}
	if (d.Tier == api.TierSandbox) != (to.Tier == api.TierSandbox) {
		return move(ctx, o, client, d, out, noWait, timeout)
	}
	o.say("Moving %s from %s to %s: a new box in the same zone; the bog is down while its data moves (a few minutes)", d.Bog, out.From, out.To)
	started := time.Now()
	updated, err := client.ResizeDeployment(ctx, d.ID, api.ResizeDeploymentRequest{Size: size})
	if err != nil {
		return resized{}, sizeRefusal("resize", err)
	}
	out.Deployment = updated
	if noWait {
		return out, nil
	}
	defer o.waitingFor("ctrl-c stops flop waiting, not the move", stillMoving(d.Bog, out.To), followWith(d.Bog))()
	if out.Deployment, err = waitForDeployment(ctx, client, d.ID, d.Generation, started, 2*time.Second, timeout, o.err); err != nil {
		return resized{}, err
	}
	// a move that fails leaves the bog running where it was, at its size
	if now := sizeOf(out.Deployment); now != out.To {
		return resized{}, fail("bog_failed", fmt.Sprintf("%s could not move to %s and still runs at %s: %s", d.Bog, out.To, now, orDash(out.Deployment.BoxError)),
			fmt.Sprintf("try again later (`flop bog resize %s --bog %s`), or choose another size (`flop sizes`)", out.To, d.Bog))
	}
	out.Waited = true
	return out, nil
}

// move resizes between sleepy and the other sizes: sleepy runs in the
// sandbox, the others on a box of their own, so the bog moves with its data.
// It is down from its final copy until it is healthy there; a move that
// doesn't get healthy moves back.
func move(ctx context.Context, o *ui, client *Client, d api.Deployment, out resized, noWait bool, timeout time.Duration) (resized, error) {
	o.say("Moving %s from %s to %s: the bog is down while its data moves (a few minutes)", d.Bog, out.From, out.To)
	var started api.MoveResponse
	if err := client.doJSON(ctx, http.MethodPost, "/api/v1/deployments/"+url.PathEscape(d.ID)+"/resize",
		api.ResizeDeploymentRequest{Size: out.To}, &started); err != nil {
		return resized{}, sizeRefusal("resize", err)
	}
	if noWait {
		return out, nil
	}
	// its deployment is replaced by the one on the other side, so there is
	// none to wait on by name until it has moved: its status says how it goes
	defer o.waitingFor("ctrl-c stops flop waiting, not the move", stillMoving(d.Bog, out.To), fmt.Sprintf("see how it goes with `flop bog status --bog %s`", d.Bog))()
	p := newProgress(o.err)
	defer p.end()
	phase := "" // the last one said
	deadline := time.Now().Add(timeout)
	for {
		if time.Now().After(deadline) {
			return resized{}, fail("timeout", fmt.Sprintf("%s is still moving after %s", d.Bog, timeout), fmt.Sprintf("follow with `flop bog status --bog %s`", d.Bog))
		}
		select {
		case <-ctx.Done():
			return resized{}, ctx.Err()
		case <-time.After(movePoll):
		}
		b, err := client.GetBog(ctx, d.Bog)
		if err != nil {
			if transient(err) {
				continue
			}
			return resized{}, err
		}
		if mv := b.Moving; mv != nil {
			// each phase as it starts, then what its deployment on the other
			// side says, as a deploy's wait says it
			if mv.Phase != phase {
				phase = mv.Phase
				p.say(movePhase(*mv))
			}
			// for a moment after the switch the bog's deployment is still the
			// one it left, stopping: only the one on the other side is its start
			if d := b.Deployment; mv.Phase == api.MoveStarting && d != nil && d.Tier == mv.To && d.DesiredState == api.DesiredRunning {
				status, _, _ := standing(*d, d.Generation, true)
				p.say(status)
			}
			continue
		}
		if strings.HasPrefix(b.Status, "moving") || b.Deployment == nil {
			continue // a Flower that says no more of a move than that
		}
		now := sizeOf(*b.Deployment)
		switch {
		case now == out.To && b.Healthy:
			p.say("running and healthy")
			out.Deployment, out.Waited = *b.Deployment, true
			return out, nil
		case now == out.From:
			return resized{}, fail("bog_failed", fmt.Sprintf("%s could not move to %s and runs at %s, where it was", d.Bog, out.To, now),
				fmt.Sprintf("the organization's activity in the panel says why; try again later (`flop bog resize %s --bog %s`)", out.To, d.Bog))
		}
	}
}

// how often a move is asked after
var movePoll = 3 * time.Second

// movePhase is how far a move has got, as a wait and a status say it
func movePhase(mv api.BogMoving) string {
	if mv.Phase == api.MoveStarting {
		return "its data is copied: starting it on the other side"
	}
	return "it is stopped: copying its data"
}

// stillMoving is what a ctrl-c leaves of a wait for a bog's move to a size
func stillMoving(bog, size string) string {
	return fmt.Sprintf("stopped waiting: %s is still moving to %s at Flower", bog, size)
}

// grown is what `flop bog grow` did
type grown struct {
	Bog    string `json:"bog"`
	FromGB int    `json:"from_gb"`
	ToGB   int    `json:"to_gb"`
	Waited bool   `json:"waited"`
	// Deployed: the bog runs, so its filesystem grew while it served;
	// otherwise it grows at its next deploy
	Deployed bool          `json:"deployed"`
	Data     api.BogVolume `json:"data"`
}

func (g grown) human(w io.Writer) {
	switch {
	case !g.Waited:
		fmt.Fprintf(w, "Growing the data of %s from %d to %d GB; follow with `flop bog status --bog %s`\n", g.Bog, g.FromGB, g.ToGB, g.Bog)
	case g.Deployed:
		fmt.Fprintf(w, "The data of %s is %d GB, grown while it served\n", g.Bog, g.ToGB)
	default:
		fmt.Fprintf(w, "The data of %s is %d GB; its filesystem grows at its next deploy\n", g.Bog, g.ToGB)
	}
}

// Grow grows a bog's data to sizeGB, online: EBS grows the volume and the
// box grows the filesystem while the bog runs. Data only grows, at most once
// in 6 hours. Waits until the bog's filesystem shows it unless noWait.
func Grow(ctx context.Context, o *ui, bog string, sizeGB int, noWait bool, timeout time.Duration) (grown, error) {
	client, err := loggedInClient()
	if err != nil {
		return grown{}, err
	}
	if bog == "" || sizeGB == 0 {
		return grown{}, usage("grow needs a bog and its new size", "flop bog grow --bog <name> --data 30")
	}
	b, err := client.GetBog(ctx, bog)
	if err != nil {
		return grown{}, fmt.Errorf("bog %s: %w", bog, err)
	}
	return grow(ctx, o, client, b, sizeGB, noWait, timeout)
}

func grow(ctx context.Context, o *ui, client *Client, b api.Bog, sizeGB int, noWait bool, timeout time.Duration) (grown, error) {
	if b.Data == nil {
		return grown{}, fail("not_found", fmt.Sprintf("bog %s has no data to grow", b.Name), "a bog's data starts at its first deploy (`flop bog deploy --data 30`)")
	}
	out := grown{Bog: b.Name, FromGB: b.Data.SizeGB, ToGB: sizeGB, Data: *b.Data}
	if sizeGB <= b.Data.SizeGB {
		return grown{}, usage(fmt.Sprintf("the data of %s is %d GB already; data only grows", b.Name, b.Data.SizeGB), "")
	}
	var before int64 // its filesystem's size now, if it runs
	if b.Deployment != nil && b.Deployment.Observed != nil {
		before = b.Deployment.Observed.DataSizeBytes
	}
	v, err := client.GrowBogData(ctx, b.Name, sizeGB)
	if err != nil {
		return grown{}, sizeRefusal("grow", err)
	}
	out.Data = v
	if noWait {
		return out, nil
	}
	o.say("Growing the data of %s from %d to %d GB", b.Name, out.FromGB, sizeGB)
	defer o.waitingFor("ctrl-c stops flop waiting, not the grow",
		fmt.Sprintf("stopped waiting: the data of %s is still growing to %d GB at Flower", b.Name, sizeGB),
		fmt.Sprintf("see how it goes with `flop bog status --bog %s`", b.Name))()
	p := newProgress(o.err)
	defer p.end()
	deadline := time.Now().Add(timeout)
	for {
		now, err := client.GetBog(ctx, b.Name)
		if err != nil && !transient(err) {
			return grown{}, fmt.Errorf("follow the grow: %w", err)
		}
		if err == nil && now.Data != nil {
			out.Data = *now.Data
			deployed := now.Deployment != nil && now.Deployment.DesiredState == api.DesiredRunning
			var fs int64
			if deployed && now.Deployment.Observed != nil {
				fs = now.Deployment.Observed.DataSizeBytes
			}
			switch {
			case now.Data.Pending == "" && now.Data.SizeGB < sizeGB:
				// spade asked and EC2 refused (the request is dropped)
				return grown{}, fail("bog_failed", fmt.Sprintf("Flower could not grow the data of %s (it is %d GB)", b.Name, now.Data.SizeGB),
					"try again later; if it keeps failing, Flower Computer can see why in its logs")
			case now.Data.SizeGB >= sizeGB && (!deployed || fs > before):
				out.Waited, out.Deployed = true, deployed
				return out, nil
			}
		}
		if time.Now().After(deadline) {
			return grown{}, fail("timeout", fmt.Sprintf("gave up after %s waiting for the data of %s to grow", timeout, b.Name),
				fmt.Sprintf("it may still get there: `flop bog status --bog %s`", b.Name))
		}
		select {
		case <-ctx.Done():
			return grown{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// sizeRefusal explains spade refusing a size: an unknown one points at the
// catalog; a card and the limits keep spade's own words (402, 409)
func sizeRefusal(what string, err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest {
		return fail("invalid", strings.TrimSpace(apiErr.Body), "see what may be chosen: `flop sizes`")
	}
	return fmt.Errorf("%s: %w", what, err)
}
