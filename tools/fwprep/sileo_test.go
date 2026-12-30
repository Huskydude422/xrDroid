// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func sileoFixture(t *testing.T) (string, []sileoInput) {
	t.Helper()
	dir := t.TempDir()
	bootstrap := makeTar(t, []tarEntry{
		{name: "./", kind: tar.TypeDir, mode: 0755},
		{name: "./var/jb/", kind: tar.TypeDir, mode: 0755},
		{name: "./var/jb/usr/bin/dash", kind: tar.TypeReg, mode: 0755, body: "dash"},
		{name: "./var/jb/usr/sbin/setuid", kind: tar.TypeReg, mode: 04755, body: "s"},
		{name: "./var/jb/bin/sh", kind: tar.TypeSymlink, mode: 0777, link: "/var/jb/usr/bin/dash"},
		{name: "./var/jb/usr/bin/ldrestart", kind: tar.TypeReg, mode: 0755, body: "stock"},
		{name: "./var/jb/Library/dpkg/status", kind: tar.TypeReg, mode: 0644, body: "Package: launchctl\nVersion: 1:1.1.1\nStatus: install ok installed\n\nPackage: dpkg\nStatus: install ok installed\n"},
		{name: "./etc/outside", kind: tar.TypeReg, mode: 0644, body: "no"},
		{name: "./var/jb/../../escape", kind: tar.TypeReg, mode: 0644, body: "no"},
	})
	var zst bytes.Buffer
	zw, _ := zstd.NewWriter(&zst)
	zw.Write(bootstrap)
	zw.Close()

	control := makeTar(t, []tarEntry{
		{name: "./control", kind: tar.TypeReg, mode: 0644, body: "Package: org.coolstar.sileo\nVersion: 2.5.1\n"},
	})
	data := makeTar(t, []tarEntry{
		{name: "./var/jb/Applications/", kind: tar.TypeDir, mode: 0755},
		{name: "./var/jb/Applications/Sileo.app/Sileo", kind: tar.TypeReg, mode: 0755, body: "odd"},
	})
	deb := makeDeb(map[string][]byte{
		"debian-binary":  []byte("2.0\n"),
		"control.tar.xz": makeXZ(t, control),
		"data.tar.xz":    makeXZ(t, data),
	}, []string{"debian-binary", "control.tar.xz", "data.tar.xz"})

	var inputs []sileoInput
	for i, body := range [][]byte{zst.Bytes(), deb} {
		sum := sha256.Sum256(body)
		in := sileoInput{name: sileoInputs[i].name, size: int64(len(body)), sha256: hex.EncodeToString(sum[:]), url: "https://example.invalid/"}
		if err := os.WriteFile(filepath.Join(dir, in.name), body, 0644); err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, in)
	}
	return dir, inputs
}

func TestSileoTar(t *testing.T) {
	dir, inputs := sileoFixture(t)
	var out bytes.Buffer
	if err := sileoTar(dir, inputs, &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	modes := map[string]int64{}
	tr := tar.NewReader(&out)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		got[h.Name] = string(body) + h.Linkname
		modes[h.Name] = h.Mode
		if strings.HasPrefix(h.Name, "/") || strings.Contains(h.Name, "..") || strings.HasPrefix(h.Name, "var/") {
			t.Errorf("member %q is not a path under var/jb", h.Name)
		}
	}
	for name, want := range map[string]string{
		"usr/bin/dash":                 "dash",
		"bin/sh":                       "/var/jb/usr/bin/dash",
		"Applications/Sileo.app/Sileo": "odd",
		"Library/dpkg/status": "Package: launchctl\nVersion: 99:1.2.0-idroid\nStatus: hold ok installed\n\n" +
			"Package: dpkg\nStatus: install ok installed\n\n" +
			"Package: org.coolstar.sileo\nStatus: install ok installed\nVersion: 2.5.1\n",
		"Library/dpkg/info/org.coolstar.sileo.list": "/var\n/var/jb\n/var/jb/Applications\n" +
			"/var/jb/Applications/Sileo.app/Sileo\n",
	} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
	if modes["usr/sbin/setuid"] != 04755 {
		t.Errorf("setuid mode = %o", modes["usr/sbin/setuid"])
	}
	// The command that works here comes after the bootstrap's, so it is the one left.
	if !strings.Contains(got["usr/bin/ldrestart"], "kill_proc SpringBoard") {
		t.Errorf("ldrestart = %q", got["usr/bin/ldrestart"])
	}
	for _, name := range []string{"etc/outside", "escape", "outside"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is from outside var/jb", name)
		}
	}
}

func TestSileoTarRefusesOtherFiles(t *testing.T) {
	dir, inputs := sileoFixture(t)
	path := filepath.Join(dir, inputs[1].name)
	raw, _ := os.ReadFile(path)
	raw[len(raw)-1] ^= 1
	os.WriteFile(path, raw, 0644)
	var out bytes.Buffer
	if err := sileoTar(dir, inputs, &out); err == nil {
		t.Fatal("a changed package was accepted")
	}
	if out.Len() != 0 {
		t.Fatalf("%d bytes written before the check", out.Len())
	}
}

func TestSileoInputsFor(t *testing.T) {
	for _, c := range []struct {
		ios  string
		want string
	}{
		{"15.8.8", sileoBootstrap1800.name},
		{"15", sileoBootstrap1800.name},
		{"18.7.12", sileoInputs[0].name},
		{"27.2.1", sileoInputs[0].name},
		{"", sileoInputs[0].name},
		{"x", sileoInputs[0].name},
	} {
		got := sileoInputsFor(c.ios)
		if len(got) != 2 || got[0].name != c.want || got[1] != sileoInputs[1] {
			t.Errorf("sileoInputsFor(%q) = %v, want %s first", c.ios, got, c.want)
		}
	}
}
