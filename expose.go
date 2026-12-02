package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"

	"github.com/flowercomputers/flop/api"
)

// projectPort is the port the project's bog listens on, read from the
// Dockerfile at its root before anything is uploaded: see dockerfilePort.
func projectPort() (port int, exposed bool, err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return 0, false, err
	}
	root, err := gitRoot(cwd)
	if err != nil {
		return 0, false, usage(err.Error(), "run flop inside the project's git repository")
	}
	src, err := os.ReadFile(filepath.Join(root, dockerfileName))
	if err != nil {
		return 0, false, err
	}
	return dockerfilePort(src)
}

// dockerfilePort is the port a bog built from this Dockerfile listens on.
// Its last stage, which is the image that runs, says: one EXPOSE is the
// port (exposed), and none is the default, where the bog reads PORT. Either
// way PORT is set to it. EXPOSE in an earlier stage or a base image does not
// count. A bog receives its requests on one TCP port, so more than one, a
// range, UDP, or a port that is not a number yet (a variable) is refused,
// saying what to write instead.
//
// The Dockerfile is read with the parser the build uses, so a line
// continuation, a heredoc or the escape directive means here what it means
// there; one the parser cannot read is refused with its reason.
func dockerfilePort(dockerfile []byte) (port int, exposed bool, err error) {
	parsed, err := parser.Parse(bytes.NewReader(dockerfile))
	var stages []instructions.Stage
	if err == nil {
		stages, _, err = instructions.Parse(parsed.AST, nil)
	}
	if err == nil && len(stages) == 0 {
		err = fmt.Errorf("it has no FROM")
	}
	if err != nil {
		return 0, false, usage("the Dockerfile could not be read: "+err.Error(),
			"flop reads it as the build does. If it builds elsewhere, it may use a newer Dockerfile syntax than this flop knows: `flop update`")
	}
	var ports []int
	seen := map[int]bool{}
	for _, cmd := range stages[len(stages)-1].Commands {
		expose, ok := cmd.(*instructions.ExposeCommand)
		if !ok {
			continue
		}
		for _, word := range expose.Ports {
			number, protocol, _ := strings.Cut(word, "/")
			switch {
			case strings.Contains(word, "$"):
				return 0, false, usage(fmt.Sprintf("EXPOSE %s: flop reads the port before building, so it must be a number", word),
					fmt.Sprintf("write the number, or remove the EXPOSE to listen on $PORT (%d)", api.DefaultPort))
			case protocol != "" && !strings.EqualFold(protocol, "tcp"):
				return 0, false, usage(fmt.Sprintf("EXPOSE %s: a bog receives its requests over TCP", word),
					"EXPOSE the one TCP port requests should go to")
			case strings.Contains(number, "-"):
				return 0, false, usage(fmt.Sprintf("EXPOSE %s: a range is several ports, and a bog receives traffic on one", word),
					"EXPOSE the one port requests should go to")
			}
			n, err := strconv.Atoi(number)
			if err != nil {
				return 0, false, usage(fmt.Sprintf("EXPOSE %s: that is not a port", word), "a port is a number from 1024 to 65535")
			}
			if !seen[n] {
				seen[n] = true
				ports = append(ports, n)
			}
		}
	}
	switch {
	case len(ports) == 0:
		return api.DefaultPort, false, nil
	case len(ports) > 1:
		list := make([]string, len(ports))
		for i, p := range ports {
			list[i] = strconv.Itoa(p)
		}
		return 0, false, usage(fmt.Sprintf("the Dockerfile's last stage exposes %d ports (%s), but a bog receives traffic on one", len(ports), strings.Join(list, ", ")),
			"EXPOSE only the port requests should go to. A port used only inside the bog (an API behind a proxy, say) needs no EXPOSE: have it listen on 127.0.0.1")
	case ports[0] < 1024:
		return 0, false, usage(fmt.Sprintf("EXPOSE %d: a bog runs without root and cannot listen below 1024", ports[0]),
			fmt.Sprintf("EXPOSE a port from 1024 up, or remove the EXPOSE and listen on $PORT (%d)", api.DefaultPort))
	case ports[0] > 65535:
		return 0, false, usage(fmt.Sprintf("EXPOSE %d: a port is from 1024 to 65535", ports[0]), "")
	}
	return ports[0], true, nil
}
