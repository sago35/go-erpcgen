package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func serverCode(t *testing.T, p *Program) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := generateServer(&buf, p); err != nil {
		t.Fatalf("generateServer() error = %v", err)
	}
	return gofmt(t, buf.Bytes())
}

func TestGenerateServer_Golden(t *testing.T) {
	tests := map[string]string{
		"testdata/wioterminal-rtl8720dn.idl": "rtl8720dn/rpc_server.go",
	}
	for _, name := range goldenIDLs {
		tests["testdata/golden/"+name+".idl"] = "testdata/golden/" + name + ".server.golden"
	}
	for idl, golden := range tests {
		t.Run(idl, func(t *testing.T) {
			compare(t, golden, serverCode(t, parseIDL(t, idl)))
		})
	}
}

func TestRunServer(t *testing.T) {
	out := filepath.Join(t.TempDir(), "rpc_server.go")
	if err := runServer("testdata/golden/calc.idl", out); err != nil {
		t.Fatal(err)
	}
	compare(t, "testdata/golden/calc.server.golden", gofmt(t, mustRead(t, out)))

	bad := filepath.Join(t.TempDir(), "bad.idl")
	if err := os.WriteFile(bad, []byte("interface a { f(mystery x) -> void }"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = filepath.Join(t.TempDir(), "rpc_server.go")
	if err := runServer(bad, out); err == nil {
		t.Error("runServer() succeeded, want an error")
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("runServer() wrote a file although generation failed")
	}
}

func TestGenerateServer_Unsupported(t *testing.T) {
	tests := []struct {
		name string
		idl  string
	}{
		{"nullable scalar", "interface a { f(uint8 x @nullable) -> void }"},
		{"array of uint16", "interface a { f(uint16[4] x) -> void }"},
		{"unknown type", "interface a { f(mystery x) -> void }"},
		{"nullable string return", "interface a { f() -> @nullable string }"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewParser(NewLexer(tt.idl)).ParserProgram()
			if err := generateServer(&bytes.Buffer{}, p); err == nil {
				t.Error("generateServer() succeeded, want an error")
			}
		})
	}
}

// TestGenerateServer_RoundTrip compiles the generated client and server together
// with testdata/roundtrip and runs the client stubs against the server and the wire format.
func TestGenerateServer_RoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles generated code")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	p := parseIDL(t, "testdata/golden/calc.idl")

	dir := t.TempDir()
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", []byte("module roundtrip\n\ngo 1.22\n"))
	write("rpc.go", clientCode(t, p))
	write("rpc_server.go", serverCode(t, p))
	for _, name := range []string{"stub.go", "roundtrip_test.go"} {
		write(name, mustRead(t, filepath.Join("testdata", "roundtrip", name)))
	}

	cmd := exec.Command(goBin, "test", "-count=1", "-vet=off", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test failed: %v\n%s", err, out)
	}
}
