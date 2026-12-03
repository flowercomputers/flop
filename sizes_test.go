package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flowercomputers/flop/api"
)

// sizingSpade acts out spade for one bog: a resize moves it (old box, then a
// new one at the new size), a grow grows its volume and then its filesystem.
// 402, 409 and 400 for the sizes spade would refuse.
type sizingSpade struct {
	mu   sync.Mutex
	d    api.Deployment
	data api.BogVolume
	// failMove: the move fails, the bog stays where it was (no capacity)
	failMove bool
	tooSoon  bool
}

func newSizingSpade(t *testing.T) (*sizingSpade, *Client) {
	s := &sizingSpade{
		d: api.Deployment{ID: "d1", Bog: "search", PeaterID: "i-old", Size: "small", MemoryGB: 4, CPU: "standard", Generation: 3,
			DesiredState: api.DesiredRunning, BoxManaged: true, BoxState: api.BoxReady,
			Observed: &api.Observation{State: api.BogStateRunning, Healthy: true, Generation: 3, At: time.Now(), DataSizeBytes: 20 << 30}},
		data: api.BogVolume{Bog: "search", VolumeID: "vol-1", SizeGB: 20, AttachedTo: "i-old"},
	}
	later := func(fn func()) {
		go func() {
			time.Sleep(60 * time.Millisecond)
			s.mu.Lock()
			defer s.mu.Unlock()
			fn()
		}()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/deployments", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		json.NewEncoder(w).Encode(api.ListDeploymentsResponse{Deployments: []api.Deployment{s.d}})
	})
	mux.HandleFunc("GET /api/v1/bogs/{name}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		d, v := s.d, s.data
		json.NewEncoder(w).Encode(api.Bog{Name: "search", Deployment: &d, Data: &v})
	})
	memory := map[string]int{"small": 4, "medium": 8, "large": 16, "xlarge": 32, "4xlarge": 128}
	mux.HandleFunc("GET /api/v1/sizes", func(w http.ResponseWriter, r *http.Request) {
		var sizes []api.Size
		for _, name := range []string{"small", "medium", "large", "xlarge", "4xlarge"} {
			sizes = append(sizes, api.Size{Name: name, MemoryGB: memory[name], Tier: api.TierStandard})
		}
		json.NewEncoder(w).Encode(api.SizesResponse{Sizes: sizes})
	})
	mux.HandleFunc("POST /api/v1/deployments/{id}/resize", func(w http.ResponseWriter, r *http.Request) {
		var req api.ResizeDeploymentRequest
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Size {
		case "":
			http.Error(w, "no size named", http.StatusBadRequest)
			return
		case "xlarge":
			http.Error(w, "a card on file is needed for a box of its own", http.StatusPaymentRequired)
			return
		case "4xlarge":
			http.Error(w, "over the organization's limit: past its 64 GB limit", http.StatusConflict)
			return
		}
		s.mu.Lock()
		s.d.BoxState = api.BoxMoving
		resp := s.d
		s.mu.Unlock()
		later(func() {
			if s.failMove {
				s.d.BoxState, s.d.BoxError = api.BoxReady, "EC2 has no large box (r7g.large) in us-east-2a right now"
				s.d.Observed.At = time.Now()
				return
			}
			s.d.PeaterID, s.d.BoxState, s.d.Size, s.d.MemoryGB = "i-new", api.BoxReady, req.Size, memory[req.Size]
			s.d.Observed = &api.Observation{State: api.BogStateRunning, Healthy: true, Generation: 3, At: time.Now()}
		})
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("PATCH /api/v1/bogs/{name}/data", func(w http.ResponseWriter, r *http.Request) {
		var req api.GrowBogDataRequest
		json.NewDecoder(r.Body).Decode(&req)
		if s.tooSoon {
			http.Error(w, "this bog's data changed size less than 6 hours ago; it may grow again after 2026-10-30T20:00:00Z", http.StatusConflict)
			return
		}
		s.mu.Lock()
		s.data.Pending = "grow"
		resp := s.data
		s.mu.Unlock()
		later(func() {
			s.data.SizeGB, s.data.Pending = req.SizeGB, ""
			later(func() { s.d.Observed.DataSizeBytes = int64(req.SizeGB) << 30 }) // then its filesystem
		})
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(resp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return s, NewClient(Config{URLs: URLConfig{APIBaseURL: srv.URL}, LocalConfig: LocalConfig{APIKey: "t", OrganizationID: "flower"}})
}

func TestResizeWaitsForTheMove(t *testing.T) {
	s, client := newSizingSpade(t)
	o, _, errs := testUI("", false, true)
	r, err := resize(context.Background(), o, client, s.d, "large", false, 5*time.Second)
	if err != nil || !r.Waited || r.From != "small" || r.To != "large" || r.Deployment.PeaterID != "i-new" {
		t.Fatalf("resize: %v %+v\n%s", err, r, errs)
	}
	if !strings.Contains(errs.String(), "down while its data moves") {
		t.Fatalf("does not say the bog is down: %s", errs)
	}
	// its own size: nothing asked
	if r, err := resize(context.Background(), o, client, r.Deployment, "large", false, time.Second); err != nil || !r.Unchanged {
		t.Fatalf("to its own size: %v %+v", err, r)
	}
}

func TestResizeThatFailsSaysWhereTheBogIs(t *testing.T) {
	s, client := newSizingSpade(t)
	s.failMove = true
	o, _, _ := testUI("", false, true)
	_, err := resize(context.Background(), o, client, s.d, "large", false, 5*time.Second)
	e := classify(err)
	if e.Code != "bog_failed" || !strings.Contains(e.Message, "still runs at small") || !strings.Contains(e.Message, "r7g.large") {
		t.Fatalf("a failed move: %+v", e)
	}
}

func TestResizeRefusals(t *testing.T) {
	s, client := newSizingSpade(t)
	o, _, _ := testUI("", false, true)
	for size, want := range map[string]struct {
		code string
		exit int
		hint string
	}{
		"huge":    {"usage", 2, "flop sizes"}, // no such name: not asked of Flower at all
		"xlarge":  {"payment_required", 9, ""},
		"4xlarge": {"conflict", 5, ""},
	} {
		_, err := resize(context.Background(), o, client, s.d, size, false, time.Second)
		e := classify(err)
		if e.Code != want.code || exitCodes[e.Code] != want.exit || !strings.Contains(e.Hint, want.hint) {
			t.Errorf("%s: %+v", size, e)
		}
	}
}

func TestGrowWaitsForTheFilesystem(t *testing.T) {
	s, client := newSizingSpade(t)
	o, _, _ := testUI("", false, true)
	b := api.Bog{Name: "search", Deployment: &s.d, Data: &s.data}
	g, err := grow(context.Background(), o, client, b, 30, false, 5*time.Second)
	if err != nil || !g.Waited || !g.Deployed || g.FromGB != 20 || g.ToGB != 30 {
		t.Fatalf("grow: %v %+v", err, g)
	}
	s.mu.Lock()
	fs := s.d.Observed.DataSizeBytes
	s.mu.Unlock()
	if fs != 30<<30 {
		t.Fatalf("returned before the filesystem grew: %d", fs)
	}
	if _, err := grow(context.Background(), o, client, api.Bog{Name: "search", Data: &api.BogVolume{SizeGB: 30}}, 30, false, time.Second); classify(err).Code != "usage" {
		t.Fatalf("to its own size: %v", err)
	}
	if _, err := grow(context.Background(), o, client, api.Bog{Name: "search"}, 30, false, time.Second); classify(err).Code != "not_found" {
		t.Fatalf("no data: %v", err)
	}
	s.tooSoon = true
	if _, err := grow(context.Background(), o, client, api.Bog{Name: "search", Data: &api.BogVolume{SizeGB: 30}}, 40, false, time.Second); classify(err).Code != "conflict" ||
		!strings.Contains(err.Error(), "may grow again after") {
		t.Fatalf("too soon: %v", err)
	}
}

func TestSizesSaysWhatMayBeChosen(t *testing.T) {
	l := sizeList{api.SizesResponse{
		Sizes: []api.Size{
			{Name: "sleepy", MemoryGB: 2, CPU: "shared", Tier: api.TierSandbox, VCPUs: 1, Burstable: true, PricePerHour: 174, Default: true, Allowed: true},
			{Name: "xsmall", MemoryGB: 2, CPU: "standard", Tier: api.TierStandard, VCPUs: 2, Burstable: true, PricePerHour: 227, Allowed: true},
			{Name: "large", MemoryGB: 16, CPU: "standard", Tier: api.TierStandard, VCPUs: 2, PricePerHour: 1130, NotAllowed: "a card on file is needed for a box of its own"},
		},
		Data:   api.DataSizes{MinGB: 10, MaxGB: 1000, DefaultGB: 10, PricePerGBMonth: 800},
		Limits: api.Limits{MemoryGB: 64, MemoryInUseGB: 8, DataGB: 500, DataKeptGB: 20},
	}}
	var out bytes.Buffer
	l.human(&out)
	gap := regexp.MustCompile(` {2,}`)
	lines := strings.Split(out.String(), "\n")
	for i, want := range []string{
		"SIZE|MEMORY|CPU|PER HOUR|PER MONTH",
		"sleepy|2 GB|1 shared vCPU|$0.0174|$12.70|the default: sleeps when idle and wakes on a request; billed awake only",
		"xsmall|2 GB|2 vCPUs, burstable|$0.0227|$16.57",
		"large|16 GB|2 vCPUs|$0.1130|$82.49|not now: a card on file is needed for a box of its own",
	} {
		if got := strings.Join(gap.Split(strings.TrimSpace(lines[i]), -1), "|"); got != want {
			t.Errorf("line %d: got %q, want %q", i, got, want)
		}
	}
	for _, want := range []string{"flop bog deploy --size small", "flop bog resize <size>",
		"10 to 1000 GB", "$0.08 per GB", "8 of 64 GB of memory", "20 of 500 GB of data"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q:\n%s", want, out.String())
		}
	}
}

// a deployed bog asked for at another size: after the rollout it moves, and
// its data grows; asked for its own size, nothing more happens
func TestARedeployAtAnotherSizeMovesAndGrows(t *testing.T) {
	s, client := newSizingSpade(t)
	o, _, errs := testUI("", false, true)
	out := deployed{Bog: "search", Deployment: s.d, Waited: true}
	if err := resizeAfterRollout(context.Background(), o, client, &out, deployOptions{Timeout: 5 * time.Second,
		Size: sizing{Size: "small", DataGB: 10}}); err != nil || out.Resized != nil || out.Grown != nil {
		t.Fatalf("its own size, less data: %v %+v", err, out)
	}
	if err := resizeAfterRollout(context.Background(), o, client, &out, deployOptions{Timeout: 5 * time.Second,
		Size: sizing{Size: "large", DataGB: 30}}); err != nil {
		t.Fatal(err)
	}
	if out.Resized == nil || out.Resized.To != "large" || out.Grown == nil || out.Grown.ToGB != 30 || out.Deployment.Size != "large" {
		t.Fatalf("redeploy at large with 30 GB: %+v", out)
	}
	if !strings.Contains(errs.String(), "Moving search from small to large") || !strings.Contains(errs.String(), "Growing the data of search from 20 to 30 GB") {
		t.Fatalf("does not say both steps:\n%s", errs)
	}
}

func TestStatusShowsTheMachineDataAndAdvice(t *testing.T) {
	b := bogStatus{Bog: api.Bog{Name: "search", Status: "running",
		Deployment: &api.Deployment{ID: "d1", PeaterID: "i-a", Size: "large", MemoryGB: 16, CPU: "standard", Generation: 1,
			Observed: &api.Observation{State: api.BogStateRunning, Healthy: true, Generation: 1, DataUsedBytes: 12, DataSizeBytes: 100}},
		Data:   &api.BogVolume{VolumeID: "vol-1", SizeGB: 30, AttachedTo: "i-a"},
		Advice: []string{"ran out of memory 2 time(s) on its 16 GB box"}},
		Machine: &api.Size{Name: "large", MemoryGB: 16, CPU: "standard", VCPUs: 2, PricePerHour: 1130}}
	var out bytes.Buffer
	b.human(&out)
	for _, want := range []string{"large (16 GB, 2 vCPUs), $0.1130 an hour", "30 GB, 12% used", "advice: ran out of memory 2 time(s)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q:\n%s", want, out.String())
		}
	}
}

func TestStatusShowsASleepingSandboxBogOnFly(t *testing.T) {
	b := bogStatus{Bog: api.Bog{Name: "try", Status: "asleep",
		Deployment: &api.Deployment{ID: "d1", Tier: api.TierSandbox, MemoryGB: 2, CPU: "shared", Generation: 1,
			Observed: &api.Observation{State: api.BogStateAsleep, Generation: 1, Region: "ord"}}}}
	var out bytes.Buffer
	b.human(&out)
	for _, want := range []string{"try: asleep, wakes on its next request", "Fly, ord"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q:\n%s", want, out.String())
		}
	}
}

// A move between sleepy and a box says each phase as it starts, then what
// its deployment on the other side says, as a deploy's wait does; and
// `flop bog status` says how far it has got to anyone who looks meanwhile.
func TestAMoveSaysEachPhase(t *testing.T) {
	movePoll = time.Millisecond
	t.Cleanup(func() { movePoll = 3 * time.Second })
	began := time.Now()
	sleepy := api.Deployment{ID: "f1", Bog: "search", Tier: api.TierSandbox, Size: "sleepy", Generation: 4, DesiredState: api.DesiredRunning}
	onBox := api.Deployment{ID: "e1", Bog: "search", Tier: api.TierStandard, Size: "small", Generation: 1, DesiredState: api.DesiredRunning, BoxManaged: true}
	with := func(d api.Deployment, change func(*api.Deployment)) *api.Deployment { change(&d); return &d }
	moving := func(phase string) *api.BogMoving {
		return &api.BogMoving{To: api.TierStandard, Size: "small", Phase: phase, StartedAt: began}
	}
	// what Flower says of the bog, each time it is asked
	answers := []api.Bog{
		{Name: "search", Status: "moving to EC2", Deployment: &sleepy, Moving: moving(api.MoveCopying)},
		{Name: "search", Status: "moving to EC2", Deployment: &sleepy, Moving: moving(api.MoveCopying)},
		// just after the switch, the deployment it left is still the one listed
		{Name: "search", Status: "moving to EC2", Moving: moving(api.MoveStarting),
			Deployment: with(sleepy, func(d *api.Deployment) {
				d.DesiredState, d.Observed = api.DesiredDeleted, &api.Observation{State: api.BogStateStopped, Generation: 4, At: time.Now()}
			})},
		{Name: "search", Status: "moving to EC2", Moving: moving(api.MoveStarting),
			Deployment: with(onBox, func(d *api.Deployment) { d.BoxState = api.BoxLaunching })},
		{Name: "search", Status: "moving to EC2", Moving: moving(api.MoveStarting),
			Deployment: with(onBox, func(d *api.Deployment) { d.BoxState, d.PeaterID = api.BoxBooting, "i-new" })},
		{Name: "search", Status: "moving to EC2", Moving: moving(api.MoveStarting),
			Deployment: with(onBox, func(d *api.Deployment) {
				d.BoxState, d.PeaterID, d.Observed = api.BoxReady, "i-new", &api.Observation{State: api.BogStateProvisioning, Generation: 1, At: time.Now()}
			})},
		{Name: "search", Status: "running", Healthy: true,
			Deployment: with(onBox, func(d *api.Deployment) {
				d.BoxState, d.PeaterID, d.Observed = api.BoxReady, "i-new", &api.Observation{State: api.BogStateRunning, Healthy: true, Generation: 1, At: time.Now()}
			})},
	}
	asked := 0
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/sizes", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.SizesResponse{Sizes: []api.Size{
			{Name: "sleepy", MemoryGB: 2, Tier: api.TierSandbox}, {Name: "small", MemoryGB: 4, Tier: api.TierStandard}}})
	})
	mux.HandleFunc("POST /api/v1/deployments/{id}/resize", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(api.MoveResponse{ID: "m1", Bog: "search", To: api.TierStandard, Size: "small"})
	})
	mux.HandleFunc("GET /api/v1/bogs/{name}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(answers[min(asked, len(answers)-1)])
		asked++
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := NewClient(Config{URLs: URLConfig{APIBaseURL: srv.URL}, LocalConfig: LocalConfig{APIKey: "t", OrganizationID: "flower"}})

	o, _, errs := testUI("", false, false)
	r, err := resize(context.Background(), o, client, sleepy, "small", false, 5*time.Second)
	if err != nil || !r.Waited || r.From != "sleepy" || r.To != "small" || r.Deployment.ID != "e1" {
		t.Fatalf("move: %v %+v\n%s", err, r, errs)
	}
	want := []string{
		"Moving search from sleepy to small: the bog is down while its data moves (a few minutes)",
		"  0:00  it is stopped: copying its data",
		"  0:00  its data is copied: starting it on the other side",
		"  0:00  launching its box",
		"  0:00  box i-new is booting",
		"  0:00  provisioning",
		"  0:00  running and healthy",
	}
	if got := strings.Split(strings.TrimSpace(errs.String()), "\n"); !slices.Equal(got, want) {
		t.Fatalf("it said:\n%s\nwant:\n%s", errs, strings.Join(want, "\n"))
	}

	// a Flower from before this says only that it is moving: the wait says
	// nothing of phases, and still ends when the bog runs on the other side
	asked = 0
	for i := range answers {
		answers[i].Moving = nil
	}
	o, _, errs = testUI("", false, false)
	if r, err := resize(context.Background(), o, client, sleepy, "small", false, 5*time.Second); err != nil || !r.Waited ||
		strings.Contains(errs.String(), "copying") || !strings.Contains(errs.String(), "running and healthy") {
		t.Fatalf("with an older Flower: %v %+v\n%s", err, r, errs)
	}

	// status, while it moves
	var out bytes.Buffer
	bogStatus{Bog: api.Bog{Name: "search", Status: "moving to EC2", Deployment: &sleepy,
		Moving: &api.BogMoving{To: api.TierStandard, Size: "small", Phase: api.MoveCopying, StartedAt: time.Now().Add(-72 * time.Second)}}}.human(&out)
	if !strings.Contains(out.String(), "to small, for 1:12 so far; it is stopped: copying its data") {
		t.Fatalf("status: %s", out.String())
	}
}
