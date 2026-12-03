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

type deployOptions struct {
	Package   string
	Name      string // bog name; defaults to the package name
	Box       string // instance to place a NEW deployment on (manual); empty: spade launches one
	BuildOnly bool
	NoWait    bool
	Timeout   time.Duration
	Size      sizing
	Access    string // who may call a NEW bog: private or public; "" names none
}

// sizing is the machine and data a deploy asks for; zero values: what runs
// (or spade's defaults, for a new bog)
type sizing struct {
	Size   string // by name: sleepy, small, ... (`flop sizes`)
	DataGB int
}

// deployed is what `flop bog deploy` did
type deployed struct {
	Bog     string `json:"bog"`
	Created bool   `json:"created"` // a new deployment; false: a rollout of the bog's
	Build   built  `json:"build"`
	// Waited: flop followed the deployment until its box ran the image,
	// healthy. False with --no-wait: follow it with `flop bog wait`.
	Waited     bool           `json:"waited"`
	Deployment api.Deployment `json:"deployment"`
	URL        string         `json:"url,omitempty"`
	// a deployed bog asked for at another size: after the rollout, the move
	// to it, and the grow of its data
	Resized *resized `json:"resized,omitempty"`
	Grown   *grown   `json:"grown,omitempty"`
	// Access: who may call the bog now, when --access named a mode. Only a
	// new bog takes it: this differs from what was asked for one that
	// already had a URL, which keeps its own
	Access api.AccessMode `json:"access,omitempty"`
	asked  api.AccessMode
}

func (d deployed) human(w io.Writer) {
	if !d.Waited {
		fmt.Fprintf(w, "Deploying %s at generation %d; follow with `flop bog wait --bog %s`\n", d.Bog, d.Deployment.Generation, d.Bog)
	} else {
		fmt.Fprintf(w, "%s is running and healthy at generation %d\n", d.Bog, d.Deployment.Generation)
	}
	if d.Resized != nil {
		d.Resized.human(w)
	}
	if d.Grown != nil {
		d.Grown.human(w)
	}
	switch {
	case d.Access != d.asked:
		fmt.Fprintf(w, "%s stays %s: --access is for a new bog. Change this one with `flop bog access %s --bog %s`\n", d.Bog, d.Access, d.asked, d.Bog)
	case d.Access == api.AccessPublic:
		fmt.Fprintf(w, "%s is public: anyone can call it, any method, without a key\n", d.Bog)
	}
	if d.URL != "" {
		fmt.Fprintf(w, "%s\n", d.URL)
	}
	if d.Created && d.Waited && d.Access != api.AccessPublic {
		// a first deploy: how its owner calls it, whoever else may
		fmt.Fprintf(w, "call it with `flop bog curl /healthz --bog %s`\n", d.Bog)
	}
}

// DeployBog builds the current project and runs the result: a rollout if a
// deployment of this bog already exists, otherwise a new deployment on Box,
// or on a box spade launches.
// The image ref goes straight from the build to the deployment, so nobody
// copies (or mistypes) it.
func DeployBog(ctx context.Context, o *ui, opts deployOptions) (result, error) {
	if err := requireDockerfile(); err != nil {
		return nil, err
	}
	// the port the bog listens on, from the Dockerfile: a mistake there is
	// said before anything is uploaded
	port, exposed, err := projectPort()
	if err != nil {
		return nil, err
	}
	client, err := loggedInClient()
	if err != nil {
		return nil, err
	}
	if opts.Access != "" && opts.Access != string(api.AccessPrivate) && opts.Access != string(api.AccessPublic) {
		return nil, usage("--access is private or public", "")
	}
	// a size that doesn't exist is said before the build, not after it
	if opts.Size.Size != "" {
		if _, err := findSize(ctx, client, opts.Size.Size); err != nil {
			return nil, err
		}
	}
	// Flower builds while flop is connected, and cancels a build flop leaves
	stopped := "stopped: the build is cancelled, and nothing was deployed"
	if opts.BuildOnly {
		stopped = "stopped: the build is cancelled"
	}
	building := o.waitingFor("ctrl-c cancels the build", stopped, "a bog that was running still runs what it ran; when ready, run it again")
	b, err := buildImage(ctx, o, client, opts.Package, port, exposed)
	building()
	if err != nil {
		return nil, err
	}
	if opts.BuildOnly {
		return b, nil
	}

	name := opts.Name
	if name == "" {
		name = bogSlug(b.Package)
	}
	started := time.Now()
	d, created, access, err := deployImageWithAccess(ctx, client, name, opts.Box, b.Image, opts.Size, api.AccessMode(opts.Access))
	if err != nil {
		return nil, err
	}
	switch {
	case created && d.Tier == api.TierSandbox:
		o.say("Deploying %s at sleepy (%s): it sleeps when idle and wakes on its next request", d.Bog, shortID(d.ID))
	case created && d.PeaterID == "":
		o.say("Deploying %s to a new box (%s)", d.Bog, shortID(d.ID))
	case created:
		o.say("Deploying %s to %s (%s)", d.Bog, d.PeaterID, shortID(d.ID))
	default:
		o.say("Rolling %s out to generation %d on %s", d.Bog, d.Generation, box(d))
	}
	out := deployed{Bog: d.Bog, Created: created, Build: b, Deployment: d, URL: d.URL, Access: access, asked: api.AccessMode(opts.Access)}
	if !opts.NoWait {
		waiting := o.waitingFor("ctrl-c stops flop waiting, not the deploy", stillDeploying(d), followWith(d.Bog))
		out.Deployment, err = waitForDeployment(ctx, client, d.ID, d.Generation, started, 2*time.Second, opts.Timeout, o.err)
		waiting()
		if err != nil {
			return nil, err
		}
		out.Waited = true
	}
	if err := resizeAfterRollout(ctx, o, client, &out, opts); err != nil {
		return nil, err
	}
	return out, nil
}

// resizeAfterRollout: a deployed bog asked for at another machine moves to
// it, and with more data than it has, its data grows: two steps after the
// rollout, said as such. A new bog had its size in
// its create; data that is larger already stays (it only grows).
func resizeAfterRollout(ctx context.Context, o *ui, client *Client, out *deployed, opts deployOptions) error {
	want := opts.Size
	d := out.Deployment
	if want.Size != "" {
		if r, err := resize(ctx, o, client, d, want.Size, opts.NoWait, opts.Timeout); err != nil {
			return err
		} else if !r.Unchanged {
			out.Resized, out.Deployment = &r, r.Deployment
		}
	}
	if want.DataGB == 0 {
		return nil
	}
	b, err := client.GetBog(ctx, d.Bog)
	if err != nil {
		return fmt.Errorf("bog %s: %w", d.Bog, err)
	}
	if b.Data == nil || b.Data.SizeGB >= want.DataGB {
		return nil
	}
	g, err := grow(ctx, o, client, b, want.DataGB, opts.NoWait, opts.Timeout)
	if err != nil {
		return err
	}
	out.Grown = &g
	return nil
}

// deployImage rolls out an existing deployment of name, or creates one on box
// at size (a rollout keeps its size: resizeAfterRollout changes it).
func deployImage(ctx context.Context, client *Client, name, box, image string, size sizing) (api.Deployment, bool, error) {
	list, err := client.ListDeployments(ctx)
	if err != nil {
		return api.Deployment{}, false, fmt.Errorf("list deployments: %w", err)
	}
	for _, d := range list {
		if d.Bog != name || d.DesiredState != api.DesiredRunning {
			continue
		}
		if box != "" && box != d.PeaterID {
			return api.Deployment{}, false, fail("conflict", fmt.Sprintf("%s already runs on %s; --box places only a new deployment", name, d.PeaterID), fmt.Sprintf("leave out --box, or move it with `flop bog rebox --bog %s`", name))
		}
		updated, err := client.UpdateDeployment(ctx, d.ID, api.UpdateDeploymentRequest{ImageRef: image})
		if err != nil {
			return api.Deployment{}, false, fmt.Errorf("rollout: %w", err)
		}
		return updated, false, nil
	}
	req := api.CreateDeploymentRequest{Bog: name, ImageRef: image, PeaterID: box, Size: size.Size, DataGB: size.DataGB}
	if size.DataGB != 0 {
		// data kept from an earlier deployment keeps its size here (spade
		// refuses one for it); resizeAfterRollout grows it if asked for more
		if b, err := client.GetBog(ctx, name); err == nil && b.Data != nil {
			req.DataGB = 0
		}
	}
	created, err := client.CreateDeployment(ctx, req)
	var apiErr *APIError
	if box == "" && errors.As(err, &apiErr) && strings.Contains(apiErr.Body, "BOXES_ENABLED") {
		return api.Deployment{}, false, usage("this API does not launch boxes", fmt.Sprintf("pass --box <instance-id> to place %s", name))
	}
	if err != nil {
		return api.Deployment{}, false, sizeRefusal("create deployment", err)
	}
	return created, true, nil
}

// deployImageWithAccess is deployImage for a deploy that names who may call
// the bog. A bog is new until it has a URL (its first deployment gives it
// one; destroying its data takes it away), and only a new bog takes the
// access named: one that exists keeps its mode, which is `flop bog access`'s
// to change, so a routine deploy never opens a bog someone closed. It
// returns the bog's mode after the deploy ("" when want names none).
func deployImageWithAccess(ctx context.Context, client *Client, name, box, image string, size sizing, want api.AccessMode) (api.Deployment, bool, api.AccessMode, error) {
	mode, isNew := api.AccessMode(""), false
	if want != "" {
		was, err := client.GetBogAccess(ctx, name)
		var apiErr *APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound:
			mode, isNew = api.AccessPrivate, true
		case err != nil:
			return api.Deployment{}, false, "", fmt.Errorf("access: %w", err)
		default:
			mode = was.Mode
		}
	}
	d, created, err := deployImage(ctx, client, name, box, image, size)
	if err != nil {
		return api.Deployment{}, false, "", err
	}
	if isNew && want == api.AccessPublic {
		// the deployment is made, and private: say so if this fails
		set, err := client.SetBogAccess(ctx, name, api.BogAccess{Mode: want})
		if err != nil {
			return api.Deployment{}, false, "", fail("failed", fmt.Sprintf("%s is deploying, but still private: making it public failed: %v", name, err),
				fmt.Sprintf("run `flop bog access public --bog %s`, then `flop bog wait --bog %s`", name, name))
		}
		mode = set.Mode
	}
	return d, created, mode, nil
}

// stillDeploying is what a ctrl-c leaves of a wait for d
func stillDeploying(d api.Deployment) string {
	return fmt.Sprintf("stopped waiting: %s carries on at Flower, towards generation %d", d.Bog, d.Generation)
}

// waitForDeployment follows a deployment until its box reports generation gen
// running and healthy. A failure counts only if the box reported it after
// this deploy started: an error left over from an earlier attempt is stale.
func waitForDeployment(ctx context.Context, client *Client, id string, gen int64, since time.Time, interval, timeout time.Duration, out io.Writer) (api.Deployment, error) {
	deadline := time.Now().Add(timeout)
	p := newProgress(out)
	defer p.end()
	var unreachableSince time.Time
	for {
		list, err := client.ListDeployments(ctx)
		if err != nil {
			// spade restarting (a deploy of spade itself) answers 502/503 or
			// refuses connections for a few seconds: the deployment carries on
			// without us, so keep following it, for a while
			if !transient(err) || (!unreachableSince.IsZero() && time.Since(unreachableSince) > spadeOutageGrace) {
				return api.Deployment{}, fmt.Errorf("follow deployment: %w", err)
			}
			if unreachableSince.IsZero() {
				unreachableSince = time.Now()
				p.print("  Flower's API is not answering (restarting?); still following")
				p.forget()
			}
			select {
			case <-ctx.Done():
				return api.Deployment{}, ctx.Err()
			case <-time.After(interval):
			}
			continue
		}
		unreachableSince = time.Time{}
		var d *api.Deployment
		for i := range list {
			if list[i].ID == id {
				d = &list[i]
			}
		}
		if d == nil {
			return api.Deployment{}, fail("not_found", "the deployment disappeared while waiting (undeployed?)", "see `flop bog list`")
		}
		obs := d.Observed
		fresh := obs != nil && obs.At.After(since)

		// a placement problem needs a person (wrong zone, box not running);
		// waiting it out would only delay the bad news
		if d.ControlError != "" {
			return *d, fail("bog_failed", "Flower cannot place this deployment: "+d.ControlError, "")
		}
		// a ready bog's box error is a move that failed earlier: it runs where
		// it was, and the error stays until the next move
		if d.BoxError != "" && d.BoxState != api.BoxReady {
			return *d, fail("bog_failed", "Flower cannot get this deployment a box: "+d.BoxError, "")
		}
		// while it moves, its old box still reports it: done only once the
		// new box does (the move clears the old box's observation)
		moving := d.BoxState == api.BoxMoving

		switch {
		case fresh && obs.Error != "":
			return *d, fail("bog_failed", fmt.Sprintf("the box could not run generation %d: %s", gen, obs.Error),
				fmt.Sprintf("the box keeps retrying; deploy a fixed build to replace it, and see `flop bog logs --bog %s`", d.Bog))
		case !moving && fresh && obs.Generation == gen && obs.State == api.BogStateRunning && obs.Healthy:
			p.print("Running and healthy at generation %d", gen)
			return *d, nil
		}

		status, unhealthy, asleep := standing(*d, gen, fresh)
		p.say(status)

		if time.Now().After(deadline) {
			if unhealthy {
				return *d, fail("bog_failed", fmt.Sprintf("gave up after %s: generation %d is running but its health check (GET /healthz) never passed", timeout, gen),
					fmt.Sprintf("a bog must answer 200 at GET /healthz on its port, %d (its PORT); see `flop bog logs --bog %s`", d.Port, d.Bog))
			}
			if asleep {
				return *d, fail("timeout", fmt.Sprintf("gave up after %s: %s is asleep at generation %d", timeout, d.Bog, gen),
					fmt.Sprintf("a sleeping bog wakes on its next request: `flop bog curl /healthz --bog %s`, then wait again", d.Bog))
			}
			return *d, fail("timeout", fmt.Sprintf("gave up after %s (last: %s)", timeout, status),
				fmt.Sprintf("it may still get there: `flop bog wait --bog %s`, or see `flop bog status --bog %s`", d.Bog, d.Bog))
		}
		select {
		case <-ctx.Done():
			return *d, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// standing is what stands between a deployment and serving generation gen,
// as a wait says it. fresh: its box has reported since the wait began.
func standing(d api.Deployment, gen int64, fresh bool) (status string, unhealthy, asleep bool) {
	obs := d.Observed
	status = "waiting for the box to report"
	if d.Tier == api.TierSandbox {
		status = "waiting for it to start" // a sleepy bog has no box of its own
	}
	switch {
	case d.BoxState == api.BoxLaunching:
		status = "launching its box"
	case d.BoxState == api.BoxBooting:
		status = fmt.Sprintf("box %s is booting", d.PeaterID)
	case d.BoxState == api.BoxMoving:
		status = "moving to its new box"
	case d.VolumeState == api.VolumePending:
		status = "waiting for its data volume to attach"
	case obs == nil:
	case obs.State == api.BogStateUnknown:
		status = "the box has gone quiet; waiting"
	case obs.Generation < gen:
		status = fmt.Sprintf("box is still on generation %d", obs.Generation)
	case obs.State == api.BogStateAsleep:
		// a sandbox bog, idle: spade wakes one for a new generation, so
		// one that stays asleep is waiting for a request
		status = "asleep (it wakes on its next request)"
		asleep = true
	case fresh && obs.Generation == gen && obs.State == api.BogStateRunning && !obs.Healthy:
		// the peater calls a bog healthy only once GET /healthz on its
		// port answers 200; an app serving its check elsewhere never is
		status = "running, but failing its health check (GET /healthz must answer 200)"
		unhealthy = true
	default:
		status = string(obs.State)
	}
	return status, unhealthy, asleep
}

// how long flop keeps following a deployment while spade does not answer: a
// restart of spade's box takes about a minute
const spadeOutageGrace = 3 * time.Minute

// transient reports whether err means spade is briefly away (its load
// balancer has no healthy spade, or the connection failed), not a refusal.
func transient(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusBadGateway || apiErr.Status == http.StatusServiceUnavailable || apiErr.Status == http.StatusGatewayTimeout
	}
	var urlErr *url.Error
	return errors.As(err, &urlErr) && !errors.Is(err, context.Canceled)
}

// bogSlug derives a valid bog name from a cargo package name
func bogSlug(pkg string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(pkg) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// bogStatus is one bog as the panel shows it (GET /bogs/{name})
type bogStatus struct {
	api.Bog
	// Machine is the catalog's entry for its size: vCPUs and price (absent
	// when not deployed, or the catalog could not be read)
	Machine *api.Size `json:"machine,omitempty"`
}

func (b bogStatus) human(w io.Writer) {
	p := paintOf(w)
	fmt.Fprintf(w, "%s: %s", b.Name, p.health(b.Status))
	if b.Deployment != nil && b.Status != api.BogNotDeployed {
		fmt.Fprintf(w, ", %s", p.health(deploymentHealth(*b.Deployment)))
	}
	fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if mv := b.Moving; mv != nil {
		to := mv.Size
		if to == "" {
			to = mv.To
		}
		fmt.Fprintf(tw, "moving\tto %s, for %s so far; %s\n", to, clock(time.Since(mv.StartedAt)), movePhase(*mv))
	}
	if b.URL != "" {
		fmt.Fprintf(tw, "url\t%s\n", b.URL)
	}
	if d := b.Deployment; d != nil {
		// the last column: what a terminal does not show misaligns nothing
		fmt.Fprintf(tw, "deployment\t%s, generation %s\n", p.dim(d.ID), deploymentGen(*d))
		fmt.Fprintf(tw, "image\t%s\n", d.ImageRef)
		fmt.Fprintf(tw, "box\t%s\n", box(*d))
		m := sizeOf(*d)
		if s := b.Machine; s != nil {
			m += fmt.Sprintf(" (%d GB, %s), %s an hour", s.MemoryGB, cpuOf(*s), dollars(s.PricePerHour, 4))
		}
		fmt.Fprintf(tw, "size\t%s\n", m)
	}
	if b.Data != nil {
		used := ""
		if d := b.Deployment; d != nil && d.Observed != nil && d.Observed.DataSizeBytes > 0 {
			used = fmt.Sprintf(", %d%% used", d.Observed.DataUsedBytes*100/d.Observed.DataSizeBytes)
		}
		fmt.Fprintf(tw, "data\t%s, %d GB%s, %s\n", orDash(b.Data.VolumeID), b.Data.SizeGB, used, volumeState(*b.Data))
	}
	fmt.Fprintf(tw, "access\t%s, %d keys\n", b.Access, b.Keys)
	tw.Flush()
	if b.Deployment != nil {
		for _, e := range deploymentErrors(*b.Deployment) {
			fmt.Fprintf(w, "\n%s %s\n", p.red("error:"), e)
		}
	}
	for _, a := range b.Advice {
		fmt.Fprintf(w, "\nadvice: %s\n", a)
	}
}

// box is where a deployment runs: its EC2 box, or for a sandbox bog, Fly
// and its region
func box(d api.Deployment) string {
	if d.Tier != api.TierSandbox {
		return orDash(d.PeaterID)
	}
	if d.Observed != nil && d.Observed.Region != "" {
		return "Fly, " + d.Observed.Region
	}
	return "Fly"
}

func BogStatus(ctx context.Context, bog string) (bogStatus, error) {
	client, err := loggedInClient()
	if err != nil {
		return bogStatus{}, err
	}
	if bog == "" {
		return bogStatus{}, usage("status needs a bog", "flop bog status --bog <name>")
	}
	b, err := client.GetBog(ctx, bog)
	if err != nil {
		return bogStatus{}, fmt.Errorf("bog %s: %w", bog, err)
	}
	out := bogStatus{Bog: b}
	if d := b.Deployment; d != nil && b.Status != api.BogNotDeployed {
		// its vCPUs and price; status stands without them
		if sizes, err := client.GetSizes(ctx); err == nil {
			for _, s := range sizes.Sizes {
				if s.MemoryGB == d.MemoryGB && s.CPU == d.CPU { // a size with no name any more is not listed
					out.Machine = &s
				}
			}
		}
	}
	return out, nil
}

// waited is what `flop bog wait` saw: the deployment running and healthy
type waited struct {
	Bog        string         `json:"bog"`
	Deployment api.Deployment `json:"deployment"`
}

func (w waited) human(out io.Writer) {
	fmt.Fprintf(out, "%s is running and healthy at generation %d\n", w.Bog, w.Deployment.Generation)
}

// WaitForBog waits until the bog's deployment runs its current generation,
// healthy: what `flop bog deploy` does after deploying, on its own.
func WaitForBog(ctx context.Context, o *ui, bog string, timeout time.Duration) (waited, error) {
	client, err := loggedInClient()
	if err != nil {
		return waited{}, err
	}
	if bog == "" {
		return waited{}, usage("wait needs a bog", "flop bog wait --bog <name>")
	}
	d, err := resolveDeployment(ctx, client, bog)
	if err != nil {
		return waited{}, err
	}
	if d.DesiredState != api.DesiredRunning {
		return waited{}, fail("conflict", fmt.Sprintf("%s is being undeployed, not deployed", bog), "")
	}
	// only what the box reported since the deployment last changed counts
	defer o.waitingFor("ctrl-c stops flop waiting, not the bog", stillDeploying(d), followWith(d.Bog))()
	d, err = waitForDeployment(ctx, client, d.ID, d.Generation, d.UpdatedAt, 2*time.Second, timeout, o.err)
	if err != nil {
		return waited{}, err
	}
	return waited{Bog: d.Bog, Deployment: d}, nil
}
