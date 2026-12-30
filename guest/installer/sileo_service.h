// SPDX-License-Identifier: GPL-3.0-or-later
//
// Sileo's part of idroid-installd, included by idroid-installd.m where it is a daemon of its own:
// on the systems before iOS 27 (the iPhone XR and SE, the 6th generation iPad), whose optional
// rootless bootstrap is Procursus with Sileo. It puts idroid-pkgclient in place of Sileo's
// giveMeRoot helper and of the bootstrap's commands that restart things, and answers it over a
// peer-authenticated package service (/private/var/idroid/pkgd.sock). iOS 27 has idroid-daemon
// and Irisin instead, which need none of this.
#ifndef IDROID_SILEO_SERVICE_H
#define IDROID_SILEO_SERVICE_H

#include <sys/socket.h>
#include <sys/un.h>

// Relocates *fd above minFd (with FD_CLOEXEC) so posix_spawn_file_actions_adddup2 and
// posix_spawn_file_actions_addclose on parent pipe endpoints never collide with or close
// forwarded child descriptors (STDIN=0, STDOUT=1, STDERR=2, APT::Status-Fd=5, APT::Keep-Fds=6).
static inline int pkgRelocateFdAbove(int* fd, int minFd) {
  if (!fd || *fd < 0 || *fd > minFd) return 0;
  int moved = fcntl(*fd, F_DUPFD_CLOEXEC, minFd + 1);
  if (moved < 0) return -1;
  close(*fd);
  *fd = moved;
  return 0;
}

static inline int pkgRelocatePipeAbove(int p[2], int minFd) {
  if (!p) return 0;
  if (pkgRelocateFdAbove(&p[0], minFd) != 0) return -1;
  if (pkgRelocateFdAbove(&p[1], minFd) != 0) return -1;
  return 0;
}

extern int proc_pidpath(int pid, void* buffer, uint32_t buffersize);
extern int proc_pidinfo(int pid, int flavor, uint64_t arg, void* buffer, int buffersize);
extern int proc_listpids(uint32_t type, uint32_t typeinfo, void* buffer, int buffersize);

static void ensureManagedHelpers(void) {
  if (!realDirectory(@"/private/var/jb")) return;
  NSMutableDictionary<NSString*, id>* cache = [NSMutableDictionary dictionary];
  JBSignBinary signFn = ^enum AdhocSignResult(NSString* p, NSMutableDictionary<NSString*, id>* c) {
    return signBinary(p, c, NO, nil, nil, NULL, NULL);
  };
  static NSString* const kHelpers[] = {
      @"/private/var/jb/usr/bin/sbreload",
      @"/private/var/jb/usr/bin/ldrestart",
      @"/private/var/jb/usr/bin/launchctl",
      @"/private/var/jb/sbin/reboot",
  };
  for (size_t i = 0; i < sizeof(kHelpers) / sizeof(kHelpers[0]); ++i) {
    if (realDirectory(kHelpers[i].stringByDeletingLastPathComponent)) {
      (void)installPkgClientBinaryAt(kHelpers[i], kPkgClientBinary, signFn, cache);
    }
  }
  ensureUicache();
  NSString* sileoSrc = @"/private/var/jb/Applications/Sileo.app";
  if (realDirectory(sileoSrc)) {
    (void)installPkgClientBinaryAt([sileoSrc stringByAppendingPathComponent:@"giveMeRoot"],
                                   kPkgClientBinary, signFn, cache);
  }
}

// Once, before the first request is answered.
static void prepareSileoOnce(void) {
  static dispatch_once_t once;
  dispatch_once(&once, ^{
    prepareBootstrap();
    ensureManagedHelpers();
  });
}

// ---- Scoped, peer-authenticated package-management service (/private/var/idroid/pkgd.sock) ----

static const char kPkgSock[] = "/private/var/idroid/pkgd.sock";
static const uint32_t kPkgMagic = 0x4944504Bu;  // "IDPK"
static const uint32_t kPkgMaxArgs = 256u;
static const uint32_t kPkgMaxArgLen = 16384u;
static const size_t kPkgMaxTotalBytes = 256u * 1024u;

static BOOL pkgWriteAll(int fd, const void* buf, size_t len) {
  const uint8_t* p = (const uint8_t*)buf;
  while (len > 0) {
    ssize_t n = write(fd, p, len);
    if (n < 0) {
      if (errno == EINTR) continue;
      return NO;
    }
    p += (size_t)n;
    len -= (size_t)n;
  }
  return YES;
}

static BOOL pkgReadAll(int fd, void* buf, size_t len) {
  uint8_t* p = (uint8_t*)buf;
  while (len > 0) {
    ssize_t n = read(fd, p, len);
    if (n < 0) {
      if (errno == EINTR) continue;
      return NO;
    }
    if (n == 0) return NO;
    p += (size_t)n;
    len -= (size_t)n;
  }
  return YES;
}

static void pkgSendFrame(int fd, uint8_t tag, const void* data, uint32_t len) {
  uint8_t hdr[5];
  hdr[0] = tag;
  memcpy(hdr + 1, &len, sizeof len);
  if (!pkgWriteAll(fd, hdr, sizeof hdr)) return;
  if (len > 0) (void)pkgWriteAll(fd, data, len);
}

static void pkgSendExit(int fd, int32_t code) {
  pkgSendFrame(fd, 'X', &code, sizeof code);
}

static void pkgSendError(int fd, const char* msg) {
  pkgSendFrame(fd, 'E', msg, (uint32_t)strlen(msg));
  pkgSendExit(fd, 1);
}

static BOOL pkgVerifySileoBundleDir(NSString* bundleDir) {
  if (!bundleDir) return NO;
  NSDictionary* info = installDictionary([bundleDir stringByAppendingPathComponent:@"Info.plist"]);
  NSString* bid = [info isKindOfClass:NSDictionary.class] ? info[@"CFBundleIdentifier"] : nil;
  return [bid isKindOfClass:NSString.class] && [bid isEqualToString:@"org.coolstar.SileoStore"];
}

static BOOL pkgIsDirectRebootHelperPath(const char* peerReal) {
  return strcmp(peerReal, "/private/var/jb/usr/bin/sbreload") == 0 ||
         strcmp(peerReal, "/private/var/jb/usr/bin/ldrestart") == 0 ||
         strcmp(peerReal, "/private/var/jb/usr/bin/launchctl") == 0 ||
         strcmp(peerReal, "/private/var/jb/sbin/reboot") == 0;
}

static BOOL authenticatePkgPeer(int cfd, BOOL* outRebootOnly) {
  if (outRebootOnly) *outRebootOnly = NO;
  int32_t peerPid = 0;
  socklen_t plen = sizeof peerPid;
  if (getsockopt(cfd, 0 /* SOL_LOCAL */, 2 /* LOCAL_PEERPID */, &peerPid, &plen) != 0 ||
      plen != sizeof peerPid || peerPid <= 1) {
    return NO;
  }

  char peerRaw[4096];
  if (proc_pidpath(peerPid, peerRaw, (uint32_t)sizeof peerRaw) <= 0) return NO;
  char peerReal[PATH_MAX];
  if (!realpath(peerRaw, peerReal)) return NO;

  uint32_t shortInfo[16] = {0};
  if (proc_pidinfo(peerPid, 13, 0, shortInfo, (int)sizeof shortInfo) < 16) return NO;
  int32_t ppid = (int32_t)shortInfo[1];
  if (ppid <= 1) return NO;

  char parentRaw[4096];
  if (proc_pidpath(ppid, parentRaw, (uint32_t)sizeof parentRaw) <= 0) return NO;
  char parentReal[PATH_MAX];
  if (!realpath(parentRaw, parentReal)) return NO;

  const char* kContainerPrefix = "/private/var/containers/Bundle/Application/";
  const char* kJbAppsPrefix = "/private/var/jb/Applications/";

  if (pkgIsDirectRebootHelperPath(peerReal)) {
    const char* kSileoSuffix = "/Sileo.app/Sileo";
    size_t plenStr = strlen(parentReal);
    size_t slen = strlen(kSileoSuffix);
    if (plenStr <= slen || strcmp(parentReal + plenStr - slen, kSileoSuffix) != 0) return NO;
    if (strncmp(parentReal, kContainerPrefix, strlen(kContainerPrefix)) != 0 &&
        strncmp(parentReal, kJbAppsPrefix, strlen(kJbAppsPrefix)) != 0) {
      return NO;
    }
    size_t bLen = plenStr - strlen("/Sileo");
    NSString* bundleDir = [[NSString alloc] initWithBytes:parentReal length:bLen encoding:NSUTF8StringEncoding];
    if (!pkgVerifySileoBundleDir(bundleDir)) return NO;
    if (outRebootOnly) *outRebootOnly = YES;
    return YES;
  }

  const char* kHelperSuffix = "/Sileo.app/giveMeRoot";
  size_t len = strlen(peerReal);
  size_t sufLen = strlen(kHelperSuffix);
  if (len <= sufLen || strcmp(peerReal + len - sufLen, kHelperSuffix) != 0) return NO;
  if (strncmp(peerReal, kContainerPrefix, strlen(kContainerPrefix)) != 0 &&
      strncmp(peerReal, kJbAppsPrefix, strlen(kJbAppsPrefix)) != 0) {
    return NO;
  }

  size_t bundleLen = len - strlen("/giveMeRoot");
  NSString* bundleDir = [[NSString alloc] initWithBytes:peerReal length:bundleLen encoding:NSUTF8StringEncoding];
  if (!pkgVerifySileoBundleDir(bundleDir)) return NO;

  NSString* expectedParent = [bundleDir stringByAppendingPathComponent:@"Sileo"];
  return strcmp(parentReal, expectedParent.fileSystemRepresentation) == 0;
}

static BOOL pkgHasDotDot(const char* p) {
  if (!p || p[0] != '/') return YES;
  const char* cur = p;
  while (*cur) {
    while (*cur == '/') ++cur;
    const char* seg = cur;
    while (*cur && *cur != '/') ++cur;
    size_t slen = (size_t)(cur - seg);
    if (slen == 2 && seg[0] == '.' && seg[1] == '.') return YES;
  }
  return NO;
}

static const char* pkgNormalizePath(const char* p) {
  if (strncmp(p, "/private/var/", 13) == 0 || strncmp(p, "/private/tmp/", 13) == 0 ||
      strcmp(p, "/private/tmp") == 0) {
    return p + 8;
  }
  return p;
}

static BOOL pkgMatchesDir(const char* norm, const char* dir) {
  size_t dlen = strlen(dir);
  return strncmp(norm, dir, dlen) == 0 && (norm[dlen] == '/' || norm[dlen] == '\0');
}

static BOOL pkgIsWritablePath(const char* p) {
  if (pkgHasDotDot(p)) return NO;
  const char* n = pkgNormalizePath(p);
  if (!(pkgMatchesDir(n, "/var/jb/etc/apt") ||
        pkgMatchesDir(n, "/var/jb/var/lib/apt") ||
        pkgMatchesDir(n, "/var/jb/var/cache/apt") ||
        pkgMatchesDir(n, "/var/jb/Library/dpkg") ||
        pkgMatchesDir(n, "/var/jb/Library/LaunchDaemons") ||
        pkgMatchesDir(n, "/var/jb/tmp"))) {
    return NO;
  }
  char probe[PATH_MAX];
  if (snprintf(probe, sizeof probe, "%s", p) >= (int)sizeof probe) return NO;
  char resolved[PATH_MAX];
  while (!realpath(probe, resolved)) {
    char* slash = strrchr(probe, '/');
    if (!slash || slash == probe) return NO;
    *slash = '\0';
  }
  const char* rn = pkgNormalizePath(resolved);
  return pkgMatchesDir(rn, "/var/jb/etc/apt") ||
         pkgMatchesDir(rn, "/var/jb/var/lib/apt") ||
         pkgMatchesDir(rn, "/var/jb/var/cache/apt") ||
         pkgMatchesDir(rn, "/var/jb/Library/dpkg") ||
         pkgMatchesDir(rn, "/var/jb/Library/LaunchDaemons") ||
         pkgMatchesDir(rn, "/var/jb/tmp");
}

static BOOL pkgIsReadableSourcePath(const char* p) {
  if (pkgIsWritablePath(p)) return YES;
  if (pkgHasDotDot(p)) return NO;
  const char* n = pkgNormalizePath(p);
  return pkgMatchesDir(n, "/var/mobile/Containers/Data/Application") ||
         pkgMatchesDir(n, "/tmp");
}

static BOOL pkgIsValidChmodMode(const char* m) {
  if (!m || !m[0]) return NO;
  size_t len = strlen(m);
  if (len >= 3 && len <= 4) {
    BOOL octal = YES;
    for (size_t i = 0; i < len; ++i) {
      if (m[i] < '0' || m[i] > '7') { octal = NO; break; }
    }
    if (octal) return YES;
  }
  const char* p = m;
  while (*p == 'u' || *p == 'g' || *p == 'o' || *p == 'a') ++p;
  if (*p != '+' && *p != '-' && *p != '=') return NO;
  ++p;
  if (!*p) return NO;
  while (*p) {
    if (*p != 'r' && *p != 'w' && *p != 'x' && *p != 'X') return NO;
    ++p;
  }
  return YES;
}

static BOOL pkgIsValidChownSpec(const char* s) {
  if (!s || !s[0]) return NO;
  const char* colon = strchr(s, ':');
  const char* parts[2] = {s, colon ? colon + 1 : NULL};
  size_t lens[2] = {colon ? (size_t)(colon - s) : strlen(s), colon ? strlen(colon + 1) : 0};
  if (lens[0] == 0 && lens[1] == 0) return NO;
  for (int i = 0; i < 2; ++i) {
    if (!parts[i] || lens[i] == 0) continue;
    for (size_t j = 0; j < lens[i]; ++j) {
      char c = parts[i][j];
      if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '-')) {
        return NO;
      }
    }
  }
  return YES;
}

static void pkgKillByExactPath(const char* const* targets, size_t nTargets) {
  int bytes = proc_listpids(1 /* PROC_ALL_PIDS */, 0, NULL, 0);
  if (bytes <= 0) return;
  size_t count = (size_t)bytes / sizeof(int32_t) + 32;
  int32_t* pids = (int32_t*)calloc(count, sizeof(int32_t));
  if (!pids) return;
  int got = proc_listpids(1, 0, pids, (int)(count * sizeof(int32_t)));
  size_t n = got > 0 ? (size_t)got / sizeof(int32_t) : 0;
  for (size_t t = 0; t < nTargets; ++t) {
    for (size_t i = 0; i < n; ++i) {
      if (pids[i] <= 1) continue;
      char p[4096];
      if (proc_pidpath(pids[i], p, (uint32_t)sizeof p) > 0) {
        if (strcmp(p, targets[t]) == 0 ||
            (strcmp(targets[t], "Sileo") == 0 && strstr(p, "/Sileo.app/Sileo") != NULL)) {
          kill(pids[i], SIGKILL);
        }
      }
    }
  }
  free(pids);
}

static void pkgRestartSpringBoard(void) {
  static const char* const kTargets[] = {
      "/Applications/Preferences.app/Preferences",
      "/System/Library/CoreServices/SpringBoard.app/SpringBoard",
      "Sileo",
  };
  pkgKillByExactPath(kTargets, 3);
}

// The Android app watches this marker and uses Kernel.restartPhone to stop every guest
// process and launch a new ikernel/launchd boot. A SpringBoard kill is not a userspace reboot.
static BOOL pkgRestartUserspace(void) {
  const char* tmp = "/private/var/idroid/reboot-request.tmp";
  const char* marker = "/private/var/idroid/reboot-request";
  int fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0600);
  if (fd < 0) return NO;
  const char request[] = "restart\n";
  BOOL written = write(fd, request, sizeof(request) - 1) == sizeof(request) - 1;
  if (close(fd) != 0) written = NO;
  if (!written || rename(tmp, marker) != 0) {
    unlink(tmp);
    return NO;
  }
  return YES;
}

static void closePipePair(int p[2]) {
  if (p[0] >= 0) { close(p[0]); p[0] = -1; }
  if (p[1] >= 0) { close(p[1]); p[1] = -1; }
}

static int pkgRunAllowedBinary(int cfd, const char* binPath, uint32_t argc, char* const* argv) {
  BOOL wantStatusFd5 = NO;
  BOOL wantFinishFd6 = NO;
  for (uint32_t i = 1; i < argc; ++i) {
    if (strcmp(argv[i], "-oAPT::Status-Fd=5") == 0 ||
        strcmp(argv[i], "APT::Status-Fd=5") == 0) {
      wantStatusFd5 = YES;
    } else if (strcmp(argv[i], "-oAPT::Keep-Fds::=6") == 0 ||
               strcmp(argv[i], "APT::Keep-Fds::=6") == 0) {
      wantFinishFd6 = YES;
    }
  }

  int outPipe[2] = {-1, -1};
  int errPipe[2] = {-1, -1};
  int st5Pipe[2] = {-1, -1};
  int fin6Pipe[2] = {-1, -1};
  // Relocate every pipe endpoint above fd 6 so adddup2 onto 1/2/5/6 and subsequent addclose
  // actions can never close or clobber the forwarded child descriptors.
  if (pipe(outPipe) != 0 || pkgRelocatePipeAbove(outPipe, 6) != 0 ||
      pipe(errPipe) != 0 || pkgRelocatePipeAbove(errPipe, 6) != 0 ||
      (wantStatusFd5 && (pipe(st5Pipe) != 0 || pkgRelocatePipeAbove(st5Pipe, 6) != 0)) ||
      (wantFinishFd6 && (pipe(fin6Pipe) != 0 || pkgRelocatePipeAbove(fin6Pipe, 6) != 0))) {
    closePipePair(outPipe);
    closePipePair(errPipe);
    closePipePair(st5Pipe);
    closePipePair(fin6Pipe);
    pkgSendError(cfd, "idroid-pkgd: pipe failed\n");
    return 1;
  }

  posix_spawn_file_actions_t fa;
  posix_spawn_file_actions_init(&fa);
  posix_spawn_file_actions_addopen(&fa, STDIN_FILENO, "/dev/null", O_RDONLY, 0);
  posix_spawn_file_actions_adddup2(&fa, outPipe[1], STDOUT_FILENO);
  posix_spawn_file_actions_adddup2(&fa, errPipe[1], STDERR_FILENO);
  if (wantStatusFd5) posix_spawn_file_actions_adddup2(&fa, st5Pipe[1], 5);
  if (wantFinishFd6) posix_spawn_file_actions_adddup2(&fa, fin6Pipe[1], 6);
  posix_spawn_file_actions_addclose(&fa, outPipe[0]);
  posix_spawn_file_actions_addclose(&fa, outPipe[1]);
  posix_spawn_file_actions_addclose(&fa, errPipe[0]);
  posix_spawn_file_actions_addclose(&fa, errPipe[1]);
  if (wantStatusFd5) {
    posix_spawn_file_actions_addclose(&fa, st5Pipe[0]);
    posix_spawn_file_actions_addclose(&fa, st5Pipe[1]);
  }
  if (wantFinishFd6) {
    posix_spawn_file_actions_addclose(&fa, fin6Pipe[0]);
    posix_spawn_file_actions_addclose(&fa, fin6Pipe[1]);
  }

  char* envp[10];
  int ei = 0;
  envp[ei++] = (char*)"PATH=/var/jb/usr/bin:/var/jb/bin:/var/jb/usr/sbin:/var/jb/sbin:/usr/bin:/bin:/usr/sbin:/sbin";
  envp[ei++] = (char*)"HOME=/var/root";
  envp[ei++] = (char*)"TMPDIR=/var/jb/tmp";
  envp[ei++] = (char*)"TERM=dumb";
  envp[ei++] = (char*)"DEBIAN_FRONTEND=noninteractive";
  if (wantFinishFd6) {
    envp[ei++] = (char*)"CYDIA=6 1";
    envp[ei++] = (char*)"SILEO=6 1";
  }
  envp[ei] = NULL;

  pid_t child = -1;
  int rc = pkgSpawn(&child, binPath, &fa, 0, argv, envp);
  posix_spawn_file_actions_destroy(&fa);
  close(outPipe[1]);
  close(errPipe[1]);
  if (st5Pipe[1] >= 0) close(st5Pipe[1]);
  if (fin6Pipe[1] >= 0) close(fin6Pipe[1]);
  if (rc != 0) {
    close(outPipe[0]);
    close(errPipe[0]);
    if (st5Pipe[0] >= 0) close(st5Pipe[0]);
    if (fin6Pipe[0] >= 0) close(fin6Pipe[0]);
    char msg[160];
    snprintf(msg, sizeof msg, "idroid-pkgd: spawn %s failed: %s\n", binPath, strerror(rc));
    pkgSendError(cfd, msg);
    return 1;
  }

  struct pollfd pfds[4] = {
      {outPipe[0], POLLIN, 0},
      {errPipe[0], POLLIN, 0},
      {st5Pipe[0], POLLIN, 0},
      {fin6Pipe[0], POLLIN, 0},
  };
  static const uint8_t kTags[4] = {'O', 'E', '5', '6'};
  int openCount = 2 + (st5Pipe[0] >= 0 ? 1 : 0) + (fin6Pipe[0] >= 0 ? 1 : 0);
  uint8_t buf[4096];
  while (openCount > 0) {
    int pr = poll(pfds, 4, -1);
    if (pr < 0) {
      if (errno == EINTR) continue;
      break;
    }
    for (int i = 0; i < 4; ++i) {
      if (pfds[i].fd < 0 || !pfds[i].revents) continue;
      if (pfds[i].revents & (POLLIN | POLLHUP | POLLERR)) {
        ssize_t n = read(pfds[i].fd, buf, sizeof buf);
        if (n > 0) {
          pkgSendFrame(cfd, kTags[i], buf, (uint32_t)n);
        } else if (n == 0 || (n < 0 && errno != EINTR)) {
          close(pfds[i].fd);
          pfds[i].fd = -1;
          --openCount;
        }
      }
    }
  }
  for (int i = 0; i < 4; ++i) {
    if (pfds[i].fd >= 0) close(pfds[i].fd);
  }

  int status = 0;
  while (waitpid(child, &status, 0) < 0 && errno == EINTR) {}
  int32_t code = WIFEXITED(status) ? WEXITSTATUS(status) : (WIFSIGNALED(status) ? 128 + WTERMSIG(status) : 1);
  pkgSendExit(cfd, code);
  return code;
}

static const char* pkgResolveCommandName(const char* raw) {
  if (!raw || !raw[0]) return NULL;
  if (!strchr(raw, '/')) return raw;
  static const char* const kPrefixes[] = {
      "/var/jb/usr/bin/",
      "/private/var/jb/usr/bin/",
      "/var/jb/bin/",
      "/private/var/jb/bin/",
      "/var/jb/usr/sbin/",
      "/private/var/jb/usr/sbin/",
      "/var/jb/sbin/",
      "/private/var/jb/sbin/",
      "/usr/bin/",
      "/bin/",
      "/usr/sbin/",
      "/sbin/",
  };
  for (size_t i = 0; i < sizeof(kPrefixes) / sizeof(kPrefixes[0]); ++i) {
    size_t plen = strlen(kPrefixes[i]);
    if (strncmp(raw, kPrefixes[i], plen) == 0 && raw[plen] && !strchr(raw + plen, '/')) {
      return raw + plen;
    }
  }
  return NULL;
}

static void handlePkgClient(int cfd) {
  prepareSileoOnce();

  BOOL rebootOnly = NO;
  if (!authenticatePkgPeer(cfd, &rebootOnly)) {
    NSLog(@"pkgd: rejected unauthorized peer");
    pkgSendError(cfd, "idroid-pkgd: unauthorized caller\n");
    close(cfd);
    return;
  }

  uint32_t hdr[2] = {0, 0};
  if (!pkgReadAll(cfd, hdr, sizeof hdr) || hdr[0] != kPkgMagic || hdr[1] == 0 || hdr[1] > kPkgMaxArgs) {
    pkgSendError(cfd, "idroid-pkgd: invalid request\n");
    close(cfd);
    return;
  }

  uint32_t argc = hdr[1];
  char** argv = (char**)calloc((size_t)argc + 1, sizeof(char*));
  if (!argv) {
    close(cfd);
    return;
  }

  size_t total = 0;
  BOOL ok = YES;
  for (uint32_t i = 0; i < argc; ++i) {
    uint32_t len = 0;
    if (!pkgReadAll(cfd, &len, sizeof len) || len > kPkgMaxArgLen || total + len > kPkgMaxTotalBytes) {
      ok = NO;
      break;
    }
    argv[i] = (char*)malloc((size_t)len + 1);
    if (!argv[i] || (len > 0 && !pkgReadAll(cfd, argv[i], len))) {
      ok = NO;
      break;
    }
    argv[i][len] = '\0';
    total += len;
  }

  if (!ok) {
    pkgSendError(cfd, "idroid-pkgd: truncated request\n");
    goto done;
  }

  const char* cmd = pkgResolveCommandName(argv[0]);
  if (!cmd) {
    pkgSendError(cfd, "idroid-pkgd: command not permitted\n");
    goto done;
  }

  if (strcmp(cmd, "sbreload") == 0) {
    if (argc != 1) {
      pkgSendError(cfd, "idroid-pkgd: invalid sbreload arguments\n");
    } else {
      pkgRestartSpringBoard();
      pkgSendExit(cfd, 0);
    }
    goto done;
  }

  if (strcmp(cmd, "ldrestart") == 0 || strcmp(cmd, "reboot") == 0 ||
      strcmp(cmd, "userspace_reboot") == 0) {
    BOOL argsOk = (argc == 1) || (argc == 2 && strcmp(cmd, "reboot") == 0 && strcmp(argv[1], "-q") == 0);
    if (!argsOk) {
      pkgSendError(cfd, "idroid-pkgd: invalid reboot arguments\n");
    } else {
      if (pkgRestartUserspace()) pkgSendExit(cfd, 0);
      else pkgSendError(cfd, "idroid-pkgd: could not request guest reboot\n");
    }
    goto done;
  }

  if (strcmp(cmd, "launchctl") == 0) {
    BOOL allowReload = NO;
    BOOL userspace = NO;
    if (argc >= 2 && strcmp(argv[1], "reboot") == 0) {
      allowReload = YES;
      userspace = YES;
    } else if (argc >= 3 && (strcmp(argv[1], "kickstart") == 0 || strcmp(argv[1], "stop") == 0)) {
      for (uint32_t i = 2; i < argc; ++i) {
        if (strcasestr(argv[i], "SpringBoard") != NULL) { allowReload = YES; break; }
      }
    }
    if (!allowReload) {
      pkgSendError(cfd, "idroid-pkgd: launchctl action not permitted\n");
    } else {
      if (userspace && !pkgRestartUserspace())
        pkgSendError(cfd, "idroid-pkgd: could not request guest reboot\n");
      else {
        if (!userspace) pkgRestartSpringBoard();
        pkgSendExit(cfd, 0);
      }
    }
    goto done;
  }

  if (rebootOnly) {
    pkgSendError(cfd, "idroid-pkgd: command not permitted for reboot helper\n");
    goto done;
  }

  if (strcmp(cmd, "sync") == 0) {
    if (argc != 1) {
      pkgSendError(cfd, "idroid-pkgd: invalid sync arguments\n");
    } else {
      sync();
      pkgSendExit(cfd, 0);
    }
    goto done;
  }

  if (strcmp(cmd, "whoami") == 0) {
    if (argc != 1) {
      pkgSendError(cfd, "idroid-pkgd: invalid whoami arguments\n");
    } else {
      pkgSendFrame(cfd, 'O', "root\n", 5);
      pkgSendExit(cfd, 0);
    }
    goto done;
  }

  if (strcmp(cmd, "uicache") == 0) {
    @autoreleasepool { registerJBApps(); }
    pkgSendExit(cfd, 0);
    goto done;
  }

  static const char* const kPkgManagers[] = {
      "apt-get", "apt", "dpkg", "dpkg-deb", "dpkg-query", "dpkg-divert", "dpkg-trigger",
  };
  for (size_t i = 0; i < sizeof(kPkgManagers) / sizeof(kPkgManagers[0]); ++i) {
    if (strcmp(cmd, kPkgManagers[i]) == 0) {
      char binPath[128];
      snprintf(binPath, sizeof binPath, "/var/jb/usr/bin/%s", cmd);
      char* orig0 = argv[0];
      argv[0] = binPath;
      pkgRunAllowedBinary(cfd, binPath, argc, argv);
      argv[0] = orig0;
      @autoreleasepool {
        ensureManagedHelpers();
        registerJBApps();
      }
      goto done;
    }
  }

  static const char* const kScopedFileOps[] = {
      "mv", "cp", "rm", "mkdir", "chmod", "chown", "touch", "ln",
  };
  BOOL isFileOp = NO;
  for (size_t i = 0; i < sizeof(kScopedFileOps) / sizeof(kScopedFileOps[0]); ++i) {
    if (strcmp(cmd, kScopedFileOps[i]) == 0) { isFileOp = YES; break; }
  }
  if (isFileOp) {
    uint32_t posIdx[kPkgMaxArgs];
    uint32_t nPos = 0;
    BOOL afterDashDash = NO;
    for (uint32_t i = 1; i < argc; ++i) {
      if (!afterDashDash && strcmp(argv[i], "--") == 0) { afterDashDash = YES; continue; }
      if (!afterDashDash && argv[i][0] == '-' && argv[i][1] != '\0') {
        if (argv[i][1] == '-') {
          pkgSendError(cfd, "idroid-pkgd: flag not permitted\n");
          goto done;
        }
        for (const char* f = argv[i] + 1; *f; ++f) {
          if (*f != 'f' && *f != 'r' && *f != 'R' && *f != 'p' && *f != 'v' &&
              *f != 'n' && *f != 's' && *f != 'i' && *f != 'a') {
            pkgSendError(cfd, "idroid-pkgd: flag not permitted\n");
            goto done;
          }
        }
        continue;
      }
      posIdx[nPos++] = i;
    }

    BOOL allowed = NO;
    if (strcmp(cmd, "mv") == 0 || strcmp(cmd, "cp") == 0) {
      if (nPos >= 2 && pkgIsWritablePath(argv[posIdx[nPos - 1]])) {
        allowed = YES;
        for (uint32_t k = 0; k + 1 < nPos; ++k) {
          if (!pkgIsReadableSourcePath(argv[posIdx[k]])) { allowed = NO; break; }
        }
      }
    } else if (strcmp(cmd, "ln") == 0) {
      if (nPos == 2 && pkgIsWritablePath(argv[posIdx[0]]) && pkgIsWritablePath(argv[posIdx[1]])) {
        allowed = YES;
      }
    } else if (strcmp(cmd, "chmod") == 0) {
      if (nPos >= 2 && pkgIsValidChmodMode(argv[posIdx[0]])) {
        allowed = YES;
        for (uint32_t k = 1; k < nPos; ++k) {
          if (!pkgIsWritablePath(argv[posIdx[k]])) { allowed = NO; break; }
        }
      }
    } else if (strcmp(cmd, "chown") == 0) {
      if (nPos >= 2 && pkgIsValidChownSpec(argv[posIdx[0]])) {
        allowed = YES;
        for (uint32_t k = 1; k < nPos; ++k) {
          if (!pkgIsWritablePath(argv[posIdx[k]])) { allowed = NO; break; }
        }
      }
    } else {  // rm, mkdir, touch
      if (nPos >= 1) {
        allowed = YES;
        for (uint32_t k = 0; k < nPos; ++k) {
          if (!pkgIsWritablePath(argv[posIdx[k]])) { allowed = NO; break; }
        }
      }
    }

    if (!allowed) {
      pkgSendError(cfd, "idroid-pkgd: path outside package-manager directories\n");
      goto done;
    }

    char binPath[128];
    snprintf(binPath, sizeof binPath, "/var/jb/usr/bin/%s", cmd);
    char* orig0 = argv[0];
    argv[0] = binPath;
    pkgRunAllowedBinary(cfd, binPath, argc, argv);
    argv[0] = orig0;
    goto done;
  }

  pkgSendError(cfd, "idroid-pkgd: command not permitted\n");

done:
  for (uint32_t i = 0; i < argc; ++i) free(argv[i]);
  free(argv);
  close(cfd);
}

static void watchPkgService(void) {
  dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
    prepareSileoOnce();
    if (!realDirectory(@"/private/var/jb")) return;
    mkdir("/private/var/idroid", 0755);
    unlink(kPkgSock);
    int sfd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (sfd < 0) {
      NSLog(@"pkgd: socket failed: %s", strerror(errno));
      return;
    }
    struct sockaddr_un addr;
    memset(&addr, 0, sizeof addr);
    addr.sun_family = AF_UNIX;
    snprintf(addr.sun_path, sizeof addr.sun_path, "%s", kPkgSock);
    if (bind(sfd, (struct sockaddr*)&addr, sizeof addr) != 0) {
      NSLog(@"pkgd: bind %s failed: %s", kPkgSock, strerror(errno));
      close(sfd);
      return;
    }
    chmod(kPkgSock, 0666);
    if (listen(sfd, 16) != 0) {
      NSLog(@"pkgd: listen failed: %s", strerror(errno));
      close(sfd);
      return;
    }
    for (;;) {
      int cfd = accept(sfd, NULL, NULL);
      if (cfd < 0) {
        if (errno == EINTR) continue;
        break;
      }
      dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        @autoreleasepool { handlePkgClient(cfd); }
      });
    }
    close(sfd);
  });
}

#endif  // IDROID_SILEO_SERVICE_H
