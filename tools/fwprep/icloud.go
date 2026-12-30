// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/blacktop/go-plist"
)

// iCloud Drive's domains, as fileproviderd keeps them for its extension.
const icloudDomains = "private/var/mobile/Library/Application Support/FileProvider/com.apple.CloudDocs.iCloudDriveFileProvider/Domains.plist"

// The entry every provider has, also one without a domain of its own.
const defaultDomain = "NSFileProviderDomainDefaultIdentifier"

// forgetICloudDrive takes back the domain that iCloud Drive registered on an earlier start.
// ikernel has no dataless files, which iCloud Drive keeps what is not downloaded in, so bird
// cannot open its session and does not run (launchdDisabledLabels). fileproviderd starts a
// domain that is still registered all the same, over and over: more than a processor's time
// for as long as iOS runs. Everything else of the domain stays where it is.
func forgetICloudDrive(root string) error {
	guest, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer guest.Close()
	info, err := guest.Lstat(icloudDomains)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unexpected file type at %s", icloudDomains)
	}
	raw, err := guest.ReadFile(icloudDomains)
	if err != nil {
		return err
	}
	doc := map[string]any{}
	if _, err := plist.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(icloudDomains), err)
	}
	left := map[string]any{}
	if d, ok := doc[defaultDomain]; ok {
		left[defaultDomain] = d
	}
	if len(left) == len(doc) {
		return nil
	}
	out, err := plist.Marshal(left, plist.BinaryFormat)
	if err != nil {
		return err
	}
	f, err := guest.Open(icloudDomains)
	if err != nil {
		return err
	}
	meta := readGuestMetaXattrs(int(f.Fd()))
	f.Close()
	return replaceGuestFile(guest, icloudDomains, out, info.Mode().Perm(), meta)
}
