// SPDX-License-Identifier: GPL-3.0-or-later
// Whether any installed tweak may ask for a process, from the list that `fwprep job` writes
// before the boot (tools/fwprep/tweaktargets.go). The tweak loader looks at every tweak's filter
// in the process it is loaded into, and finds a filter's bundle by listing the folders of all
// that is loaded: a tenth of a boot in processes that no tweak names.
#pragma once

#include <fcntl.h>
#include <limits.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#define IDROID_TWEAK_TARGETS "/private/var/idroid/tweak-targets"
#define IDROID_TWEAK_TARGETS_MAX (64 * 1024)

// The whole of a small file with a 0 after it, or NULL. The caller frees it.
static inline char *idroidReadSmallFile(const char *path, size_t *length) {
    int fd = open(path, O_RDONLY | O_CLOEXEC);
    if (fd < 0)
        return NULL;
    char *text = malloc(IDROID_TWEAK_TARGETS_MAX + 1);
    size_t used = 0;
    ssize_t got = 0;
    while (text && used < IDROID_TWEAK_TARGETS_MAX &&
           (got = read(fd, text + used, IDROID_TWEAK_TARGETS_MAX - used)) > 0)
        used += (size_t)got;
    close(fd);
    if (!text || got < 0 || used == IDROID_TWEAK_TARGETS_MAX) {
        free(text);
        return NULL;
    }
    text[used] = 0;
    *length = used;
    return text;
}

static inline int idroidHasLine(const char *text, const char *line) {
    const size_t length = strlen(line);
    for (const char *at = text; (at = strstr(at, line)) != NULL; at++) {
        if ((at == text || at[-1] == '\n') && at[length] == '\n')
            return 1;
    }
    return 0;
}

// Whether the list is of the tweaks now in `root`: it has each folder of theirs as it is.
static inline int idroidTweakTargetsCurrent(const char *text, const char *root) {
    static const char *const kDirs[] = {"/usr/lib/TweakInject",
                                        "/Library/MobileSubstrate/DynamicLibraries"};
    for (size_t i = 0; i < sizeof(kDirs) / sizeof(kDirs[0]); i++) {
        char path[PATH_MAX], line[PATH_MAX + 64];
        struct stat st;
        if (snprintf(path, sizeof(path), "%s%s", root, kDirs[i]) >= (int)sizeof(path))
            return 0;
        if (stat(path, &st) != 0)
            continue;
        snprintf(line, sizeof(line), "dir %lld %s", (long long)st.st_mtime, path);
        if (!idroidHasLine(text, line))
            return 0;
    }
    return 1;
}

// Whether the process has loaded a library whose path ends in one of the list's.
static inline int idroidHasListedLibrary(const char *text, const char *(*image)(uint32_t), uint32_t count) {
    for (const char *at = text; (at = strstr(at, "\nlib ")) != NULL;) {
        at += 5;
        const char *end = strchr(at, '\n');
        const size_t length = end ? (size_t)(end - at) : strlen(at);
        for (uint32_t i = 0; i < count; i++) {
            const char *path = image(i);
            const size_t size = path ? strlen(path) : 0;
            if (size >= length && memcmp(path + size - length, at, length) == 0)
                return 1;
        }
    }
    return 0;
}

// 0 where no tweak in the list can be meant for the process: `name` is its program's, `info` its
// Info.plist, or NULL if it has none, `image` its `count` libraries' paths. 1 otherwise, also for
// a list that says nothing.
static inline int idroidTweaksMayWant(const char *text, const char *root, const char *name,
                                      const void *info, size_t infoLength,
                                      const char *(*image)(uint32_t), uint32_t count) {
    const size_t length = text ? strlen(text) : 0;
    if (length < 4 || strcmp(text + length - 4, "end\n") != 0 || strncmp(text, "v1\n", 3) != 0)
        return 1;
    if (idroidHasLine(text, "all") || !idroidTweakTargetsCurrent(text, root))
        return 1;
    char line[NAME_MAX + 8];
    if (snprintf(line, sizeof(line), "exe %s", name) >= (int)sizeof(line) || idroidHasLine(text, line))
        return 1;
    for (const char *at = text; info && (at = strstr(at, "\nid ")) != NULL;) {
        at += 4;
        const char *end = strchr(at, '\n');
        if (end > at && memmem(info, infoLength, at, (size_t)(end - at)))
            return 1;
    }
    return idroidHasListedLibrary(text, image, count);
}
