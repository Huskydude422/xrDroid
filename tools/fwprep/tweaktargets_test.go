// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/blacktop/go-plist"
)

func writeBinaryPlist(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := plist.Marshal(v, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestTweakTargets(t *testing.T) {
	root := t.TempDir()
	writeBinaryPlist(t, filepath.Join(root, "System/Library/CoreServices/SystemVersion.plist"), map[string]any{"ProductBuildVersion": "24B156"})
	writeBinaryPlist(t, filepath.Join(root, "System/Library/Frameworks/UIKit.framework/Info.plist"), map[string]any{"CFBundleIdentifier": "com.apple.UIKit"})
	jb := filepath.Join(root, "private/var/jb")
	tweaks := filepath.Join(jb, "usr/lib/TweakInject")
	tweak := func(name string, filter map[string]any) {
		t.Helper()
		writeBinaryPlist(t, filepath.Join(tweaks, name+".plist"), map[string]any{"Filter": filter})
		if err := os.WriteFile(filepath.Join(tweaks, name+".dylib"), nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what, want string) {
		t.Helper()
		if err := syncTweakTargets(root); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(root, tweakTargetsPath))
		if err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(tweaks)
		if err != nil {
			t.Fatal(err)
		}
		at := st.ModTime().Unix()
		if want = fmt.Sprintf(want, at, at); string(got) != want {
			t.Errorf("%s:\n%swant:\n%s", what, got, want)
		}
	}
	tweak("A", map[string]any{"Executables": []string{"akd", "accountsd"}, "Bundles": []string{"com.apple.Preferences"}})
	link := filepath.Join(jb, "Library/MobileSubstrate/DynamicLibraries")
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/var/jb/usr/lib/TweakInject", link); err != nil {
		t.Fatal(err)
	}
	dirs := "dir %d /var/jb/usr/lib/TweakInject\ndir %d /var/jb/Library/MobileSubstrate/DynamicLibraries\n"
	check("names alone", "v1\n"+dirs+"exe accountsd\nexe akd\nid com.apple.Preferences\nend\n")
	// Any process may have UIKit loaded: the hook sees whether it has.
	tweak("B", map[string]any{"Bundles": []string{"com.apple.uikit"}})
	check("a framework", "v1\n"+dirs+"exe accountsd\nexe akd\nid com.apple.Preferences\nid com.apple.uikit\nlib /UIKit.framework/UIKit\nend\n")
	tweak("B", map[string]any{"Classes": []string{"NSObject"}})
	check("another filter", "v1\nall\n"+dirs+"exe accountsd\nexe akd\nid com.apple.Preferences\nend\n")
	if err := os.RemoveAll(jb); err != nil {
		t.Fatal(err)
	}
	if err := syncTweakTargets(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, tweakTargetsPath)); !os.IsNotExist(err) {
		t.Errorf("the list is still there: %v", err)
	}
}
