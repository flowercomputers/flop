package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/flowercomputers/flop/api"
)

// bogList is the organization's bogs, by name (GET /bogs): each as `flop bog
// status` shows one
type bogList struct {
	Bogs []api.Bog `json:"bogs"`
}

func ListBogs(ctx context.Context) (bogList, error) {
	client, err := loggedInClient()
	if err != nil {
		return bogList{}, err
	}
	bogs, err := client.ListBogs(ctx)
	if err != nil {
		return bogList{}, fmt.Errorf("list bogs: %w", err)
	}
	if bogs == nil {
		bogs = []api.Bog{}
	}
	return bogList{Bogs: bogs}, nil
}

func (l bogList) human(w io.Writer) {
	if len(l.Bogs) == 0 {
		fmt.Fprintln(w, "No bogs. Deploy one from a project with `flop bog deploy`.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATUS\tHEALTH\tMACHINE\tDATA\tACCESS\tURL")
	for _, b := range l.Bogs {
		health, size, data := "-", "-", "-"
		if d := b.Deployment; d != nil && b.Status != api.BogNotDeployed {
			health, size = deploymentHealth(*d), machine(d.MemoryGB, d.CPU)
		}
		if b.Data != nil {
			data = fmt.Sprintf("%d GB", b.Data.SizeGB)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", b.Name, b.Status, health, size, data, b.Access, orDash(b.URL))
	}
	tw.Flush()
}
