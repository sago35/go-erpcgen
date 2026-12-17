package main

import (
	"bytes"
	"flag"
	"go/format"
	"os"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// goldenIDLs are the testdata/golden/*.idl files; each has a .client.golden and a .server.golden.
var goldenIDLs = []string{"scalars", "structs", "calc"}

func parseIDL(t *testing.T, path string) *Program {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p := NewParser(NewLexer(string(b))).ParserProgram()
	if p == nil {
		t.Fatalf("%s: ParserProgram() returned nil", path)
	}
	return p
}

// clientCode returns the gofmt'ed client code for p.
// generateGoCode prints to stdout, so stdout is redirected to a file meanwhile.
func clientCode(t *testing.T, p *Program) []byte {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "client")
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = f
	err = generateGoCode(p)
	os.Stdout = stdout
	// Windows cannot remove a file that is still open, which fails the t.TempDir() cleanup.
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatalf("generateGoCode() error = %v", err)
	}
	return gofmt(t, mustRead(t, f.Name()))
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gofmt(t *testing.T, src []byte) []byte {
	t.Helper()
	b, err := format.Source(src)
	if err != nil {
		t.Fatalf("generated code does not parse: %v\n%s", err, src)
	}
	return b
}

// compare checks got against the golden file, or rewrites the file with -update.
func compare(t *testing.T, golden string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := mustRead(t, golden); !bytes.Equal(got, want) {
		t.Errorf("generated code differs from %s; run go test -update and review the diff", golden)
	}
}

func TestGenerateGoCode_Golden(t *testing.T) {
	tests := map[string]string{
		"testdata/wioterminal-rtl8720dn.idl": "rtl8720dn/rpc.go",
	}
	for _, name := range goldenIDLs {
		tests["testdata/golden/"+name+".idl"] = "testdata/golden/" + name + ".client.golden"
	}
	for idl, golden := range tests {
		t.Run(idl, func(t *testing.T) {
			compare(t, golden, clientCode(t, parseIDL(t, idl)))
		})
	}
}
