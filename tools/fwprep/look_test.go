// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/blacktop/go-plist"
)

func readFlags(t *testing.T, root, domain string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, featureFlagsDir, domain+".plist"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{}
	if _, err := plist.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func flagOff(doc map[string]any, name string) bool {
	flag, _ := doc[name].(map[string]any)
	enabled, set := flag["Enabled"].(bool)
	return set && !enabled
}

func TestSyncLookFlags(t *testing.T) {
	root := t.TempDir()
	// Nothing asked for, nothing left behind.
	if err := syncLookFlags(root, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "private")); !os.IsNotExist(err) {
		t.Fatalf("a root no look was asked for was changed: %v", err)
	}
	// An override of the user's beside ours outlives them.
	dir := filepath.Join(root, featureFlagsDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	own, err := plist.Marshal(map[string]any{"majel": map[string]any{"Enabled": false}}, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "UIKit.plist"), own, 0644); err != nil {
		t.Fatal(err)
	}
	if err := syncLookFlags(root, true, true); err != nil {
		t.Fatal(err)
	}
	for domain, names := range solariumFlags {
		doc := readFlags(t, root, domain)
		for _, name := range names {
			if !flagOff(doc, name) {
				t.Errorf("%s/%s is not off", domain, name)
			}
		}
	}
	if !flagOff(readFlags(t, root, "UIKit"), "ui_consistency") {
		t.Error("the tables' flag is not off")
	}
	// One look off again leaves the other.
	if err := syncLookFlags(root, false, true); err != nil {
		t.Fatal(err)
	}
	uikit := readFlags(t, root, "UIKit")
	if !flagOff(uikit, "ui_consistency") || uikit["keyboard_solarium_feedback"] != nil {
		t.Errorf("UIKit's flags after Liquid Glass came back: %v", uikit)
	}
	if doc := readFlags(t, root, "SwiftUI"); doc != nil {
		t.Errorf("SwiftUI's overrides are still there: %v", doc)
	}
	if err := syncLookFlags(root, false, false); err != nil {
		t.Fatal(err)
	}
	uikit = readFlags(t, root, "UIKit")
	if len(uikit) != 1 || !flagOff(uikit, "majel") {
		t.Errorf("the user's own override: %v", uikit)
	}
	if _, err := os.Stat(filepath.Join(root, lookStampRel)); !os.IsNotExist(err) {
		t.Errorf("the stamp is still there: %v", err)
	}
}

func TestSyncLookFlagsKeepsForeignOff(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, featureFlagsDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	raw, err := plist.Marshal(map[string]any{"Solarium": map[string]any{"Enabled": false}}, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SwiftUI.plist"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	if err := syncLookFlags(root, false, false); err != nil {
		t.Fatal(err)
	}
	if !flagOff(readFlags(t, root, "SwiftUI"), "Solarium") {
		t.Error("an override made by something else was removed")
	}
}

// Without its patches the dock and Control Center are of one plain color once Liquid Glass is off.
func TestSyncLookNeedsPatches(t *testing.T) {
	root := t.TempDir()
	if err := syncLook(root, false, false); err != nil {
		t.Fatal(err)
	}
	if syncLook(root, true, false) == nil {
		t.Fatal("a root without the shared cache took the look")
	}
	if doc := readFlags(t, root, "SwiftUI"); doc != nil {
		t.Errorf("the flags were turned off all the same: %v", doc)
	}
	dir := filepath.Join(root, "private/preboot/Cryptexes/OS", iosCacheDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{lookFile, lookGlassFile} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("end\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := syncLook(root, false, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{lookFile, lookGlassFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
}
