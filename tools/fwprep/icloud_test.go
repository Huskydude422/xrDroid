// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/blacktop/go-plist"
)

func TestForgetICloudDrive(t *testing.T) {
	root := t.TempDir()
	if err := forgetICloudDrive(root); err != nil {
		t.Fatalf("a root without iCloud Drive: %v", err)
	}
	path := filepath.Join(root, icloudDomains)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	state := map[string]any{"Enabled": true, "Connected": true}
	raw, err := plist.Marshal(map[string]any{defaultDomain: state, "iCloudDrive": state}, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := forgetICloudDrive(root); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc := map[string]any{}
		if _, err := plist.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc) != 1 || doc[defaultDomain] == nil {
			t.Fatalf("domains left: %v", doc)
		}
	}
}
