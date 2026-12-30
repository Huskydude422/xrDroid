// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The rootless bootstrap of the opt-in Sileo setting of the systems before iOS 27 (the iPhone XR
// and SE, the 6th generation iPad). iOS 27's is Irisin's (bootstrap.go), whose daemon they have not. iDroid carries neither Procursus's
// bootstrap nor Sileo: the app downloads both from their projects when the user turns the
// setting on, and this file says which files those are (sileoInputs: where each comes from,
// its size and its SHA-256) and makes of the two one tar archive of what goes under
// /private/var/jb, which the app unpacks (SileoBootstrap.java).
//
// The archive is the bootstrap's var/jb, then the package's var/jb over it, with the
// package entered in dpkg's status database and its file list, as dpkg would have left
// them, and commands for restarting SpringBoard that work in iDroid for a root without
// idroid-pkgclient (the app replaces them with it when it is there).

import (
	"archive/tar"
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

type sileoInput = bootstrapInput

// A new version of either is a new URL with its size and checksum, together. The bootstrap
// is Procursus's for iOS 16 and later (its packages' suite 1900); sileoInputsFor gives iOS 15
// its own (suite 1800), whose programs the older system has what they link to.
var sileoInputs = []sileoInput{
	{
		name:   "bootstrap-iphoneos-arm64.tar.zst",
		size:   20772810,
		sha256: "8354c3aa1ecdad8ebc47d9a76dfca6f830a2b757278068bd33b98bf1d638a9cb",
		url:    "https://apt.procurs.us/bootstraps/1900/bootstrap-iphoneos-arm64.tar.zst",
	},
	{
		name:   "org.coolstar.sileo_2.5.1_iphoneos-arm64.deb",
		size:   2909972,
		sha256: "8e3c90e5a7d32f4ca207a0ac30d3cfa8a13dca86a2b4e11cb3f9e5c68d7bc97a",
		url:    "https://github.com/Sileo/Sileo/releases/download/2.5.1/org.coolstar.sileo_2.5.1_iphoneos-arm64.deb",
	},
}

// iOS 15's bootstrap, in place of the first of sileoInputs.
var sileoBootstrap1800 = sileoInput{
	name:   "bootstrap-1800-iphoneos-arm64.tar.zst",
	size:   20792571,
	sha256: "a99b39bb0344ee3b42bb961325038dceae7daaec500976f3b822cf36cccf020a",
	url:    "https://apt.procurs.us/bootstraps/1800/bootstrap-iphoneos-arm64.tar.zst",
}

// sileoInputsFor gives the files for a root of iOS version ios (its ProductVersion; empty:
// a version that is not known, which takes the newer bootstrap).
func sileoInputsFor(ios string) []sileoInput {
	major, _ := strconv.Atoi(strings.SplitN(ios, ".", 2)[0])
	if major == 0 || major >= 16 {
		return sileoInputs
	}
	return []sileoInput{sileoBootstrap1800, sileoInputs[1]}
}

func sileoCmd(args []string) error {
	// An -ios VERSION after the command names the root's iOS version.
	ios := ""
	if n := len(args); n >= 3 && args[n-2] == "-ios" {
		ios, args = args[n-1], args[:n-2]
	}
	inputs := sileoInputsFor(ios)
	switch {
	case len(args) == 1 && args[0] == "list":
		for _, in := range inputs {
			fmt.Printf("%s\t%d\t%s\t%s\n", in.name, in.size, in.sha256, in.url)
		}
		return nil
	case len(args) == 2 && args[0] == "tar":
		// Standard output is the archive: an error is not to be written into it (main does).
		out := bufio.NewWriterSize(os.Stdout, 1<<20)
		err := sileoTar(args[1], inputs, out)
		if err == nil {
			err = out.Flush()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "fwprep:", err)
			os.Exit(1)
		}
		return nil
	}
	usage()
	return nil
}

// sileoTar writes the archive of /private/var/jb made of the downloads in dir. Nothing is
// written before both files are known to be the ones sileoInputs names.
func sileoTar(dir string, inputs []sileoInput, w io.Writer) error {
	if len(inputs) != 2 {
		return fmt.Errorf("expected 2 sileo inputs, got %d", len(inputs))
	}
	for _, in := range inputs {
		if err := bootstrapVerify(filepath.Join(dir, in.name), in); err != nil {
			return err
		}
	}
	control, data, err := debMembers(filepath.Join(dir, inputs[1].name))
	if err != nil {
		return err
	}
	pkg, err := debControl(control)
	if err != nil {
		return err
	}

	tw := tar.NewWriter(w)
	bootstrap, err := os.Open(filepath.Join(dir, inputs[0].name))
	if err != nil {
		return err
	}
	defer bootstrap.Close()
	zr, err := zstd.NewReader(bufio.NewReaderSize(bootstrap, 1<<20))
	if err != nil {
		return err
	}
	defer zr.Close()
	// The package's stanza goes into the bootstrap's status database where the archive has it.
	if _, err := copyJB(tw, tar.NewReader(zr), func(name string, body []byte) []byte {
		if name != "Library/dpkg/status" {
			return nil
		}
		body = holdLaunchctl(body)
		if bytes.Contains(body, []byte("Package: org.coolstar.sileo\n")) {
			return body
		}
		return appendStanza(body, pkg.stanza)
	}); err != nil {
		return fmt.Errorf("%s: %w", inputs[0].name, err)
	}

	dr, err := decompressed(data.name, data.body)
	if err != nil {
		return err
	}
	defer dr.Close()
	files, err := copyJB(tw, tar.NewReader(dr), nil)
	if err != nil {
		return fmt.Errorf("%s: %w", inputs[1].name, err)
	}
	// dpkg's list of the package's files: paths in the guest, the directories above them too.
	list := "/var\n/var/jb\n"
	for _, f := range files {
		list += "/var/jb/" + f + "\n"
	}
	if err := tarFile(tw, "Library/dpkg/info/org.coolstar.sileo.list", 0644, []byte(list)); err != nil {
		return err
	}
	for _, s := range sileoShims {
		if err := tarFile(tw, s.name, 0755, []byte(s.body)); err != nil {
			return err
		}
	}
	return tw.Close()
}

// works here: the package is held, at a version no repository has.
func holdLaunchctl(status []byte) []byte {
	lines := strings.Split(string(status), "\n")
	in := false
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "Package: "):
			in = line == "Package: launchctl"
		case in && line == "Status: install ok installed":
			lines[i] = "Status: hold ok installed"
		case in && strings.HasPrefix(line, "Version: "):
			lines[i] = "Version: 99:1.2.0-idroid"
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

const sileoKillProc = `#!/var/jb/bin/sh
export PATH="/var/jb/usr/bin:/var/jb/bin:/var/jb/usr/sbin:/var/jb/sbin:$PATH"
kill_proc() {
  name="$1"
  hit=0
  if command -v killall >/dev/null 2>&1; then
    killall -9 "$name" 2>/dev/null && hit=1 || true
  fi
  if [ "$hit" = "0" ] && command -v pkill >/dev/null 2>&1; then
    pkill -9 -x "$name" 2>/dev/null && hit=1 || true
  fi
  if [ "$hit" = "0" ]; then
    for pid in $(ps -ax -o pid=,comm= 2>/dev/null | awk -v n="$name" '$2 == n || $2 ~ ("/" n "$") { print $1 }'); do
      kill -9 "$pid" 2>/dev/null || true
    done
  fi
}
`

const sileoRestartAll = sileoKillProc + "kill_proc Preferences\nkill_proc SpringBoard\nkill_proc Sileo\nexit 0\n"

// The bootstrap's own sbreload, ldrestart, reboot and launchctl ask launchd for what this
// system's launchd does not do. These end the processes instead.
var sileoShims = []struct{ name, body string }{
	{"usr/bin/sbreload", sileoKillProc + "kill_proc SpringBoard\nexit 0\n"},
	{"usr/bin/ldrestart", sileoRestartAll},
	{"sbin/reboot", sileoRestartAll},
	{"usr/bin/launchctl", `#!/var/jb/bin/sh
export PATH="/var/jb/usr/bin:/var/jb/bin:/var/jb/usr/sbin:/var/jb/sbin:$PATH"
case "${1:-}" in
  reboot)
    exec /var/jb/usr/bin/ldrestart
    ;;
  kickstart|stop)
    if printf '%s' "$*" | grep -qi "SpringBoard"; then
      exec /var/jb/usr/bin/sbreload
    fi
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`},
}
