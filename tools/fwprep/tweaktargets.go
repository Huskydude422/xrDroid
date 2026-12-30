// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/blacktop/go-plist"
)

// What the installed tweaks ask for, for SystemHook (guest/hooks/TweakTargets.h), which has no
// reader of property lists: it leaves the tweak loader out of a system process that no tweak
// can be meant for. A tweak is a library with a property list beside it, whose Filter names
// Executables, or Bundles, by the identifiers of anything the process has loaded.
const (
	tweakTargetsPath = "private/var/idroid/tweak-targets"
	// The system's frameworks by their identifiers, which any process may have loaded.
	libraryIDsPath = "private/var/idroid/library-ids"
)

var bootstrapRoots = []string{"/private/var/containers/Bundle/Application/.jbroot-000114514191980C", "/var/jb"}

var tweakDirs = []string{"usr/lib/TweakInject", "Library/MobileSubstrate/DynamicLibraries"}

// syncTweakTargets writes the list, or takes it away where there are no tweaks. Without one
// every process loads the loader, as with a list that is not of the tweaks there now.
func syncTweakTargets(root string) error {
	path := filepath.Join(root, tweakTargetsPath)
	list, err := tweakTargets(root)
	if err != nil || list == "" {
		if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
			err = errors.Join(err, e)
		}
		return err
	}
	if have, err := os.ReadFile(path); err == nil && string(have) == list {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(path, []byte(list))
}

func tweakTargets(root string) (string, error) {
	var dirs, exes, ids, libs []string
	all := false
	for _, jb := range bootstrapRoots {
		host := jb
		if jb == "/var/jb" {
			host = "/private/var/jb"
		}
		for _, sub := range tweakDirs {
			dir := filepath.Join(root, host, sub)
			// A link here is the guest's, to the other of the two or out of this root's reach.
			if st, err := os.Lstat(dir); err == nil && st.Mode()&os.ModeSymlink != 0 {
				other := filepath.Join(root, host, tweakDirs[0])
				target, err := os.Readlink(dir)
				if err != nil || dir == other || !strings.HasSuffix(target, tweakDirs[0]) {
					all = true
					continue
				}
				dir = other
			}
			st, err := os.Stat(dir)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			dirs = append(dirs, fmt.Sprintf("dir %d %s/%s", st.ModTime().Unix(), jb, sub))
			entries, err := os.ReadDir(dir)
			if err != nil {
				return "", err
			}
			for _, e := range entries {
				name, ok := strings.CutSuffix(e.Name(), ".dylib")
				if !ok {
					continue
				}
				x, i, ok := tweakFilter(filepath.Join(dir, name+".plist"))
				if !ok {
					all = true
				}
				exes, ids = append(exes, x...), append(ids, i...)
			}
		}
	}
	if len(dirs) == 0 && !all {
		return "", nil
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	slices.Sort(exes)
	exes = slices.Compact(exes)
	if len(ids) > 0 && !all {
		libraries, err := libraryIDs(root)
		if err != nil {
			return "", err
		}
		for _, id := range ids {
			if name := libraries[strings.ToLower(id)]; name != "" {
				libs = append(libs, "/"+name+".framework/"+name)
			}
		}
	}
	var out strings.Builder
	out.WriteString("v1\n")
	if all {
		out.WriteString("all\n")
	}
	for _, d := range dirs {
		out.WriteString(d + "\n")
	}
	for _, x := range exes {
		out.WriteString("exe " + x + "\n")
	}
	for _, i := range ids {
		out.WriteString("id " + i + "\n")
	}
	for _, l := range libs {
		out.WriteString("lib " + l + "\n")
	}
	out.WriteString("end\n")
	return out.String(), nil
}

// tweakFilter returns a filter's executables and bundles; not ok for one that asks for more than
// those, or cannot be read.
func tweakFilter(path string) (exes, ids []string, ok bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, false
	}
	var doc map[string]any
	if _, err := plist.Unmarshal(raw, &doc); err != nil {
		return nil, nil, false
	}
	filter, _ := doc["Filter"].(map[string]any)
	if len(filter) == 0 {
		return nil, nil, false
	}
	for key, value := range filter {
		var into *[]string
		switch key {
		case "Executables":
			into = &exes
		case "Bundles":
			into = &ids
		case "CoreFoundationVersion", "Mode":
			continue
		default:
			return nil, nil, false
		}
		names, isList := value.([]any)
		if !isList {
			return nil, nil, false
		}
		for _, n := range names {
			name, isString := n.(string)
			if !isString || name == "" || strings.ContainsAny(name, "\n\r\x00") {
				return nil, nil, false
			}
			*into = append(*into, name)
		}
	}
	return exes, ids, true
}

// libraryIDs returns the names of the system's frameworks by their identifiers, in lower case.
// Thousands of property lists are read for it once a firmware.
func libraryIDs(root string) (map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "System/Library/CoreServices/SystemVersion.plist"))
	if err != nil {
		return nil, err
	}
	var sv struct{ ProductBuildVersion string }
	if _, err := plist.Unmarshal(raw, &sv); err != nil {
		return nil, err
	}
	head := "v2 " + sv.ProductBuildVersion
	path := filepath.Join(root, libraryIDsPath)
	var lines []string
	if have, err := os.ReadFile(path); err == nil {
		lines = strings.Split(strings.TrimSuffix(string(have), "\n"), "\n")
	}
	if len(lines) < 2 || lines[0] != head {
		lines = []string{head}
		for _, dir := range []string{"System/Library/Frameworks", "System/Library/PrivateFrameworks"} {
			infos, err := filepath.Glob(filepath.Join(root, dir, "*.framework", "Info.plist"))
			if err != nil {
				return nil, err
			}
			for _, info := range infos {
				raw, err := os.ReadFile(info)
				if err != nil {
					continue
				}
				var b struct{ CFBundleIdentifier string }
				if _, err := plist.Unmarshal(raw, &b); err == nil && b.CFBundleIdentifier != "" {
					name := strings.TrimSuffix(filepath.Base(filepath.Dir(info)), ".framework")
					lines = append(lines, strings.ToLower(b.CFBundleIdentifier)+"\t"+name)
				}
			}
		}
		if len(lines) < 2 {
			return nil, fmt.Errorf("no frameworks in %s", root)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := writeFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
			return nil, err
		}
	}
	ids := make(map[string]string, len(lines))
	for _, l := range lines[1:] {
		if id, name, ok := strings.Cut(l, "\t"); ok {
			ids[id] = name
		}
	}
	return ids, nil
}
