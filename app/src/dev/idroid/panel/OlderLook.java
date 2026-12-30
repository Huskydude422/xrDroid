// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.SharedPreferences;

/**
 * The older looks an iOS with Liquid Glass still has the code of. `fwprep job -look` turns their
 * feature flags off before iOS starts (tools/fwprep/look.go), so a change shows from the next start.
 * Each device has its own choice, in the "panel" preferences.
 */
final class OlderLook {
    private static final String NO_GLASS = "no-solarium", OLD_TABLES = "old-tables";

    private OlderLook() {}

    /** Whether the device's iOS has these flags: iOS 26 and later on an iPhone or an iPad. */
    static boolean available(Device device) {
        return device == Device.PHONE || device == Device.PAD;
    }

    /** The preference of iOS without Liquid Glass. */
    static String noGlass(Device device) {
        return NO_GLASS + ":" + device;
    }

    /** The preference of the tables from before iOS 15. */
    static String oldTables(Device device) {
        return OLD_TABLES + ":" + device;
    }

    /** What `fwprep job -look` is told, or null for a device without these looks. */
    static String argument(Device device, SharedPreferences prefs) {
        if (!available(device)) return null;
        return argument(prefs.getBoolean(noGlass(device), false), prefs.getBoolean(oldTables(device), false));
    }

    static String argument(boolean noGlass, boolean oldTables) {
        if (noGlass && oldTables) return NO_GLASS + "," + OLD_TABLES;
        return noGlass ? NO_GLASS : oldTables ? OLD_TABLES : "none";
    }
}
