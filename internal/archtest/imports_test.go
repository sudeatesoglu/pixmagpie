package archtest

import (
	"bufio"
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/sudeatesoglu/pixmagpie"

type layer string

const (
	layerWiring  layer = "wiring"  // cmd/..., internal/cli, internal/service
	layerAdapter layer = "adapter" // internal/adapters/...
	layerCore    layer = "core"    // internal/core/...
	layerSupport layer = "support" // the rest of internal/
	layerStd     layer = "std"     // the standard library
	layerOther   layer = "other"   // third-party modules
)

func layerOf(pkg string) layer {
	rel, ok := strings.CutPrefix(pkg, module+"/")
	if !ok {
		first, _, _ := strings.Cut(pkg, "/")
		if !strings.Contains(first, ".") {
			// Standard library paths have no dot in their first
			// element ("net/http"); module paths do ("github.com").
			return layerStd
		}
		return layerOther
	}
	under := func(dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") }
	switch {
	case under("cmd"), under("internal/cli"), under("internal/service"):
		return layerWiring
	case under("internal/adapters"):
		return layerAdapter
	case under("internal/core"):
		return layerCore
	default:
		return layerSupport
	}
}

// forbiddenInCore are standard library packages that reach the outside
// world. Core code gets files, network and processes only through
// interfaces, so it stays pure and testable.
var forbiddenInCore = []string{"net", "os", "os/exec", "os/signal", "syscall"}

func forbiddenStd(pkg string) bool {
	for _, f := range forbiddenInCore {
		if pkg == f || (f == "net" && strings.HasPrefix(pkg, "net/")) {
			return true
		}
	}
	return false
}

// allowed reports whether package from may import package to.
// Dependencies point inward: wiring → adapters → core → support.
//
// inTest is true for imports of _test.go files. Core tests may import
// os, to read golden images from testdata; everything else holds for
// tests too (a core test that opens a socket is not a unit test).
func allowed(from, to string, inTest bool) bool {
	lf, lt := layerOf(from), layerOf(to)
	switch lf {
	case layerCore:
		if lt == layerStd {
			return !forbiddenStd(to) || (inTest && to == "os")
		}
		return lt == layerCore || lt == layerSupport || lt == layerOther
	case layerAdapter:
		return lt != layerWiring
	case layerSupport:
		return lt == layerSupport || lt == layerStd || lt == layerOther
	default:
		return true
	}
}

func TestAllowed(t *testing.T) {
	const m = module + "/"
	tests := []struct {
		from, to string
		inTest   bool
		want     bool
	}{
		{m + "internal/core/feed", m + "internal/core/actions", false, true},
		{m + "internal/core/feed", m + "internal/exitcode", false, true},
		{m + "internal/core/feed", "image/gif", false, true},
		{m + "internal/core/feed", "io", false, true},
		{m + "internal/core/feed", m + "internal/adapters/newapi", false, false},
		{m + "internal/core/feed", m + "internal/cli", false, false},
		{m + "internal/core/feed", m + "internal/service", false, false},
		{m + "internal/core/feed", "net/http", false, false},
		{m + "internal/core/feed", "net", false, false},
		{m + "internal/core/feed", "os", false, false},
		{m + "internal/core/feed", "os/exec", false, false},
		{m + "internal/core/feed", "syscall", false, false},
		{m + "internal/core", "network", false, true}, // only exact std names are forbidden
		{m + "internal/adapters/newapi", m + "internal/core/feed", false, true},
		{m + "internal/adapters/newapi", "net/http", false, true},
		{m + "internal/adapters/newapi", m + "internal/cli", false, false},
		{m + "internal/adapters/newapi", m + "internal/service", false, false},
		{m + "internal/exitcode", m + "internal/version", false, true},
		{m + "internal/exitcode", m + "internal/core/feed", false, false},
		{m + "internal/exitcode", m + "internal/adapters/newapi", false, false},
		{m + "internal/cli", m + "internal/adapters/newapi", false, true},
		{m + "internal/service", m + "internal/core/feed", false, true},
		{m + "cmd/magpie", m + "internal/cli", false, true},
		{m + "internal/core/converter", "os", true, true},
		{m + "internal/core/converter", "net/http", true, false},
		{m + "internal/core/converter", m + "internal/adapters/newapi", true, false},
	}
	for _, tt := range tests {
		if got := allowed(tt.from, tt.to, tt.inTest); got != tt.want {
			t.Errorf("allowed(%s -> %s, test %v) = %v, want %v", tt.from, tt.to, tt.inTest, got, tt.want)
		}
	}
}

// listFormat prints one line per package: its path, the imports of its
// own files, and the imports of its tests (in-package and external
// _test package), separated by "|".
const listFormat = "{{.ImportPath}}|" +
	"{{range .Imports}} {{.}}{{end}}|" +
	"{{range .TestImports}} {{.}}{{end}}" +
	"{{range .XTestImports}} {{.}}{{end}}"

// goosList are the platforms whose files are checked. go list only sees
// files built for one GOOS at a time, and hotkeys, the menu bar and the
// keychain will have per-platform files.
var goosList = []string{"darwin", "linux", "windows"}

// TestImportDirection lists every package of the module with the go
// tool, once per platform, and fails on any import that breaks a rule.
func TestImportDirection(t *testing.T) {
	for _, goos := range goosList {
		t.Run(goos, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "go", "list", "-f", listFormat, module+"/...")
			cmd.Env = append(cmd.Environ(), "GOOS="+goos)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, stderr.String())
			}
			checkImports(t, out)
		})
	}
}

func checkImports(t *testing.T, listOutput []byte) {
	t.Helper()
	checked := 0
	sc := bufio.NewScanner(bytes.NewReader(listOutput))
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "|")
		if len(parts) != 3 {
			continue
		}
		pkg := parts[0]
		checked++
		for i, imports := range parts[1:] {
			inTest := i == 1
			for _, imp := range strings.Fields(imports) {
				if !allowed(pkg, imp, inTest) {
					t.Errorf("%s (%s) must not import %s (%s, test %v)", pkg, layerOf(pkg), imp, layerOf(imp), inTest)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("go list returned no packages")
	}
}
