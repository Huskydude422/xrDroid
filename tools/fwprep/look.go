// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/blacktop/go-plist"
	"golang.org/x/sys/unix"
)

// The older looks iOS still has the code of: the one from before Liquid Glass, and the lists from
// before iOS 15. Both are behind feature flags (/System/Library/FeatureFlags), turned off in the
// Data volume's overrides, which FeatureFlags reads before the firmware's own value. What the
// flags no longer reach takes a few words of the shared cache (cache.go: oldLists, noGlassHome).

// featureFlagsDir holds the overrides, a file for each domain.
const featureFlagsDir = "private/var/preferences/FeatureFlags/Domain"

// lookStampRel remembers which flags of these an earlier start turned off, so that turning a
// look off again gives back these alone and never an override anything else made.
const lookStampRel = "private/var/idroid/look-flags.plist"

// solariumFlags are Liquid Glass's ("Solarium"): domain, then flags. SwiftUI's is the one UIKit
// and SwiftUI ask for the whole look; the others are what single parts ask in its place.
var solariumFlags = map[string][]string{
	"SwiftUI":            {"Solarium"},
	"UIKit":              {"keyboard_solarium_feedback", "solarium_split_keyboard"},
	"SpringBoard":        {"SolariumElasticHUD", "SolariumPosters"},
	"IconServices":       {"EnhancedGlass", "SolariumCornerRadius"},
	"Sharing":            {"ShareSheetSolarium"},
	"Mail":               {"SolariumSearch"},
	"AppleMediaServices": {"Solarium"},
	"CoreCDP":            {"SolariumV2"},
	"DocumentCamera":     {"CaptureLiquidGlass"},
	"SwiftMedia":         {"glassControls"},
}

// tableFlags are the inset lists of iOS 15 and later. By iOS 27 only a few screens still ask.
var tableFlags = map[string][]string{
	"PreferencesFramework": {"inset_table_style_enabled"},
	"UIKit":                {"ui_consistency"},
}

// syncLook turns the flags of the looks asked for off, and back on those an earlier start of
// this turned off that are asked for no more.
func syncLook(root string, noSolarium, oldTables bool) error {
	// Before the flags: without its patches SpringBoard is not to lose Liquid Glass.
	if err := syncLookPatches(root, noSolarium, oldTables); err != nil {
		return err
	}
	return syncLookFlags(root, noSolarium, oldTables)
}

// syncLookPatches puts the looks' files beside the cache, for ikernel, or takes them away.
func syncLookPatches(root string, noSolarium, oldTables bool) error {
	dir := filepath.Join(root, "private/preboot/Cryptexes/OS", iosCacheDir)
	var failed error
	for name, on := range map[string]bool{lookHomeFile: noSolarium, lookFile: oldTables} {
		var err error
		if on {
			err = saveCPUFile(filepath.Join(dir, cacheMainIn(dir)), dir, phoneCacheUUID, name)
		} else if err = os.Remove(filepath.Join(dir, name)); os.IsNotExist(err) {
			err = nil
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

func syncLookFlags(root string, noSolarium, oldTables bool) error {
	guest, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer guest.Close()
	want := map[string][]string{}
	add := func(flags map[string][]string) {
		for domain, names := range flags {
			want[domain] = append(want[domain], names...)
		}
	}
	if noSolarium {
		add(solariumFlags)
	}
	if oldTables {
		add(tableFlags)
	}
	had := map[string][]string{}
	if raw, err := guest.ReadFile(lookStampRel); err == nil {
		if _, err := plist.Unmarshal(raw, &had); err != nil {
			return fmt.Errorf("%s: %w", lookStampRel, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if len(want) == 0 && len(had) == 0 {
		return nil
	}
	// First what is being turned off, so that a start cut short here still knows it for its own.
	both := map[string][]string{}
	for _, flags := range []map[string][]string{want, had} {
		for domain, names := range flags {
			for _, name := range names {
				if !slices.Contains(both[domain], name) {
					both[domain] = append(both[domain], name)
				}
			}
		}
	}
	if err := writeLookStamp(guest, both); err != nil {
		return err
	}
	var failed error
	for domain, names := range both {
		if err := syncFlagDomain(guest, domain, names, want[domain]); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	if failed != nil {
		return failed
	}
	if len(want) == 0 {
		return guest.Remove(lookStampRel)
	}
	return writeLookStamp(guest, want)
}

func writeLookStamp(guest *os.Root, flags map[string][]string) error {
	raw, err := plist.Marshal(flags, plist.XMLFormat)
	if err != nil {
		return err
	}
	return replaceGuestFile(guest, lookStampRel, raw, 0644, nil)
}

// syncFlagDomain writes one domain's overrides: of ours, those in off are off, the others are
// left to the firmware. What else the file has stays as it is.
func syncFlagDomain(guest *os.Root, domain string, ours, off []string) error {
	path := filepath.Join(featureFlagsDir, domain+".plist")
	doc := map[string]any{}
	mode := os.FileMode(0644)
	var meta map[string][]byte
	info, err := guest.Lstat(path)
	exists := err == nil
	if exists {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unexpected file type at %s", path)
		}
		mode = info.Mode().Perm()
		f, err := guest.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(f)
		meta = readGuestMetaXattrs(int(f.Fd()))
		f.Close()
		if err != nil {
			return err
		}
		if _, err := plist.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	changed := false
	for _, name := range ours {
		flag, _ := doc[name].(map[string]any)
		enabled, set := flag["Enabled"].(bool)
		if slices.Contains(off, name) {
			if !set || enabled {
				doc[name] = map[string]any{"Enabled": false}
				changed = true
			}
		} else if set && !enabled {
			delete(doc, name)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if len(doc) == 0 {
		return guest.Remove(path)
	}
	raw, err := plist.Marshal(doc, plist.XMLFormat)
	if err != nil {
		return err
	}
	return replaceGuestFile(guest, path, raw, mode, meta)
}

// replaceGuestFile puts data at path in one step, with the guest's own metadata.
func replaceGuestFile(guest *os.Root, path string, data []byte, mode os.FileMode, meta map[string][]byte) error {
	if err := guest.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	id, err := randomUUID()
	if err != nil {
		return err
	}
	tmp := path + "." + id
	f, err := guest.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer guest.Remove(tmp)
	err = f.Chmod(mode)
	for name, value := range meta {
		if err == nil {
			err = unix.Fsetxattr(int(f.Fd()), name, value, 0)
		}
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return guest.Rename(tmp, path)
}
