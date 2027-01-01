package innerbwrap

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRewriteProfileMasksGolden(t *testing.T) {
	rw := NewRewriter()
	inputMasks := append([]Mask{
		{Kind: MaskROBindEmpty, Target: "$APP_HOME/.credentials.yaml"},
	}, DefaultMasks...)
	masks, err := ExpandMasks(inputMasks, func(k string) (string, bool) {
		if k == "APP_HOME" {
			return "/home/sandbox/.app", true
		}
		return "", false
	})
	if err != nil {
		t.Fatalf("ExpandMasks: %v", err)
	}

	in := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--unshare-pid",
		"--proc", "/proc",
		"--die-with-parent",
		"--tmpfs", "/tmp",
		"--bind", "/home/sandbox/workspace", "/home/sandbox/workspace",
		"--",
		"/bin/sh", "-lc", "cat /home/sandbox/.app/.credentials.yaml",
	}
	got, err := rw.Rewrite(in, Plan{
		BwrapPath: DefaultBwrapPath,
		EmptyFile: DefaultEmptyFile,
		Masks:     masks,
	})
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}

	goldenBytes, err := os.ReadFile(filepath.Join("testdata", "default.golden"))
	if err != nil {
		t.Fatalf("ReadFile golden: %v", err)
	}
	want := strings.Split(strings.TrimSpace(string(goldenBytes)), "\n")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Rewrite mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestRewriteInsertsBeforeLastSeparator(t *testing.T) {
	rw := NewRewriter()
	in := []string{"--ro-bind", "/", "/", "--", "cmd", "--", "arg"}
	got, err := rw.Rewrite(in, Plan{
		EmptyFile: "/opt/fusion/empty",
		Masks:     []Mask{{Kind: MaskTmpfs, Target: "/run/fusion"}},
	})
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	want := []string{"--ro-bind", "/", "/", "--", "cmd", "--tmpfs", "/run/fusion", "--", "arg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRewriteErrors(t *testing.T) {
	rw := NewRewriter()

	if _, err := rw.Rewrite([]string{"--ro-bind", "/", "/"}, Plan{}); !errors.Is(err, ErrNoSeparator) {
		t.Fatalf("expected ErrNoSeparator, got %v", err)
	}
	if _, err := rw.Rewrite([]string{"--", "true"}, Plan{
		Masks: []Mask{{Kind: MaskTmpfs, Target: "/proc/sys"}},
	}); !errors.Is(err, ErrProcTarget) {
		t.Fatalf("expected ErrProcTarget, got %v", err)
	}
	if _, err := rw.Rewrite([]string{"--", "true"}, Plan{
		Masks: []Mask{{Kind: MaskROBindEmpty, Target: "/proc"}},
	}); !errors.Is(err, ErrProcTarget) {
		t.Fatalf("expected ErrProcTarget for /proc, got %v", err)
	}
	if _, err := rw.Rewrite([]string{"--", "true"}, Plan{
		Masks: []Mask{{Kind: MaskTmpfs, Target: "relative/path"}},
	}); !errors.Is(err, ErrRelativePath) {
		t.Fatalf("expected ErrRelativePath, got %v", err)
	}
	if _, err := rw.Rewrite([]string{"--", "true"}, Plan{
		Masks: []Mask{{Kind: MaskROBindEmpty, Target: "$APP_HOME/.credentials.yaml"}},
	}); !errors.Is(err, ErrUnexpandedVar) {
		t.Fatalf("expected ErrUnexpandedVar, got %v", err)
	}
	if _, err := ExpandMasks([]Mask{{Kind: MaskROBindEmpty, Target: "$UNSET_VAR/secret"}}, func(string) (string, bool) {
		return "", false
	}); !errors.Is(err, ErrUnexpandedVar) {
		t.Fatalf("expected ErrUnexpandedVar from ExpandMasks, got %v", err)
	}
}
