// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.SharedPreferences;

/**
 * The older looks an iOS with Liquid Glass still has the code of. `fwprep job -look` turns their
 * feature flags off before iOS starts (tools/fwprep/look.go), so a change shows from the next start.
 */
final class OlderLook {
    /** The "panel" preferences' keys of iOS without Liquid Glass and of the lists from before iOS 15, and fwprep's names. */
    static final String NO_GLASS = "no-solarium", OLD_TABLES = "old-tables";

    private OlderLook() {}

    /** Whether they are known for the device's iOS: the iPhone 14's, whose code fwprep patches for them. */
    static boolean available(Device device) {
        return device == Device.PHONE;
    }

    /** What `fwprep job -look` is told, or null for a device without these looks. */
    static String argument(Device device, SharedPreferences prefs) {
        if (!available(device)) return null;
        return argument(prefs.getBoolean(NO_GLASS, false), prefs.getBoolean(OLD_TABLES, false));
    }

    static String argument(boolean noGlass, boolean oldTables) {
        if (noGlass && oldTables) return NO_GLASS + "," + OLD_TABLES;
        return noGlass ? NO_GLASS : oldTables ? OLD_TABLES : "none";
    }
}
