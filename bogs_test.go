package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/flowercomputers/flop/api"
)

func TestBogListShowsEveryBog(t *testing.T) {
	var out bytes.Buffer
	bogList{Bogs: []api.Bog{
		{Name: "notes", Status: "running", Healthy: true, URL: "https://notes-abc.bog.run", Access: api.AccessPublic,
			Deployment: &api.Deployment{MemoryGB: 2, CPU: "shared", Observed: &api.Observation{State: api.BogStateRunning, Healthy: true}},
			Data:       &api.BogVolume{SizeGB: 1}},
		// undeployed, its data kept
		{Name: "search", Status: api.BogNotDeployed, Access: api.AccessPrivate, Data: &api.BogVolume{SizeGB: 10}},
	}}.human(&out)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("want a header and two bogs:\n%s", out.String())
	}
	gap := regexp.MustCompile(` {2,}`)
	for i, want := range [][]string{
		{"NAME", "STATUS", "HEALTH", "MACHINE", "DATA", "ACCESS", "URL"},
		{"notes", "running", "healthy", "2 GB shared", "1 GB", "public", "https://notes-abc.bog.run"},
		{"search", "not deployed", "-", "-", "10 GB", "private", "-"},
	} {
		// columns are two or more spaces apart; a value may hold one
		if got := strings.Join(gap.Split(lines[i], -1), "|"); got != strings.Join(want, "|") {
			t.Errorf("line %d: got %q, want %q", i, got, strings.Join(want, "|"))
		}
	}

	out.Reset()
	bogList{Bogs: []api.Bog{}}.human(&out)
	if !strings.Contains(out.String(), "No bogs") {
		t.Errorf("none: %q", out.String())
	}
}
