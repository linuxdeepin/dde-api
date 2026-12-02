// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name, xml, want string
	}{
		{"second root", `<interface name="demo" version="1"/></protocol><protocol name="extra"/>`, "unexpected content after </protocol>"},
		{"trailing syntax error", `<interface name="demo" version="1"/></protocol><`, "XML syntax error"},
		{"descriptor collision", `<interface name="demo" version="1"/><interface name="demo_interface" version="1"/></protocol>`, `Go name "DemoInterface" conflicts`},
		{"method collision", `<interface name="demo" version="1"><request name="on_done"/><event name="done"/></interface></protocol>`, `Go name "OnDone" conflicts`},
		{"runtime method collision", `<interface name="demo" version="1"><request name="version"/></interface></protocol>`, `Go name "Version" conflicts`},
		{"constant collision", `<interface name="demo" version="1"><enum name="ab"><entry name="c_d" value="1"/><entry name="c__d" value="2"/></enum></interface></protocol>`, `Go name "DemoAbCD" conflicts`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "demo.xml")
			if err := os.WriteFile(path, []byte(`<protocol name="demo">`+tc.xml), 0600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err := generate(&out, "demo", []string{path}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("generate error = %v, want %q", err, tc.want)
			}
			if out.Len() != 0 {
				t.Fatalf("generated %d bytes despite invalid input", out.Len())
			}
		})
	}
}

func TestWriteOutputReplacesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bindings.go")
	old := []byte("package old\n")
	if err := os.WriteFile(path, old, 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	next := []byte("package fresh\n")
	if err := writeOutput(path, next); err != nil {
		t.Fatal(err)
	}
	previous, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(previous, old) {
		t.Fatalf("existing reader sees %q, want %q: %v", previous, old, err)
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, next) {
		t.Fatalf("new reader sees %q, want %q: %v", current, next, err)
	}
}
