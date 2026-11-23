package srv

import (
	"net"
	"strconv"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestEngineSpinBudgetReadsResolvedBudget(t *testing.T) {
	budget := func(option int) string {
		got, err := EngineSpinBudget(option)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := budget(-1); got != "0" {
		t.Fatalf("disabled resolved to %q", got)
	}
	if got := budget(7); got != "7" {
		t.Fatalf("explicit 7 resolved to %q", got)
	}
	def := budget(0)
	if n, err := strconv.Atoi(def); err != nil || n < 0 {
		t.Fatalf("default resolved to %q", def)
	}
	for _, spin := range []string{"default", "disabled", "7"} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		h, err := mawsEngine{}.ServeEcho(ln, Options{Engine: result.EngineMethod{Spin: spin, Workers: 1}})
		if err != nil {
			t.Fatal(err)
		}
		got := h.(*engineHandle).EngineRuntime()
		_ = h.Close()
		option, _ := (result.EngineMethod{Spin: spin}).SpinOption()
		if got.SpinOption != option || got.SpinBudget != budget(option) {
			t.Fatalf("%s: server reported %+v", spin, got)
		}
	}
}
