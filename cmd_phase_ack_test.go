package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestChurnPhaseAckInheritedChild(t *testing.T) {
	if os.Getenv("MAWS_TEST_PHASE_ACK_CHILD") != "1" {
		return
	}
	f, err := openPhaseAck(3)
	if err == nil {
		defer f.Close()
		err = waitPhaseAck(f, 20*time.Millisecond)
	}
	if err != nil {
		fmt.Println(err)
	} else {
		fmt.Println("acknowledged")
	}
	os.Exit(0)
}

func TestChurnPhaseAckInheritedDescriptor(t *testing.T) {
	for _, tc := range []struct {
		name, want  string
		write       []byte
		closeWriter bool
	}{
		{"success", "acknowledged", []byte{1}, false},
		{"EOF", "EOF", nil, true},
		{"timeout", "i/o timeout", nil, false},
		{"invalid", "invalid phase acknowledgement", []byte{0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			if tc.write != nil {
				if _, err := w.Write(tc.write); err != nil {
					t.Fatal(err)
				}
			}
			if tc.closeWriter {
				w.Close()
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestChurnPhaseAckInheritedChild$")
			cmd.Env = append(os.Environ(), "MAWS_TEST_PHASE_ACK_CHILD=1")
			cmd.ExtraFiles = []*os.File{r}
			start := time.Now()
			output, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(output), tc.want) {
				t.Fatalf("child: %s %v; want %s", output, err, tc.want)
			}
			if time.Since(start) > 3*time.Second {
				t.Fatal("inherited ACK wait was unbounded")
			}
		})
	}
}
