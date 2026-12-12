/* Unprivileged, inherited filesystem boundary for external CLI processes.
 * Never fall back to an unrestricted exec when Landlock is unavailable.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <linux/filter.h>
#include <linux/landlock.h>
#include <linux/seccomp.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>

#ifndef LANDLOCK_ACCESS_FS_TRUNCATE
#define LANDLOCK_ACCESS_FS_TRUNCATE (1ULL << 14)
#endif
#ifndef LANDLOCK_ACCESS_FS_IOCTL_DEV
#define LANDLOCK_ACCESS_FS_IOCTL_DEV (1ULL << 15)
#endif
#ifndef LANDLOCK_SCOPE_SIGNAL
#define LANDLOCK_SCOPE_SIGNAL (1ULL << 1)
#endif

static void fail(void) {
    fputs("External CLI isolation unavailable\n", stderr);
    _exit(125);
}

static void rule(int fd, const char *path, uint64_t rights, int optional) {
    int target = open(path, O_PATH | O_CLOEXEC);
    if (target < 0) {
        if (optional && errno == ENOENT) return;
        fail();
    }
    struct stat st;
    if (fstat(target, &st)) fail();
    if (!S_ISDIR(st.st_mode))
        rights &= LANDLOCK_ACCESS_FS_EXECUTE | LANDLOCK_ACCESS_FS_READ_FILE |
                  LANDLOCK_ACCESS_FS_WRITE_FILE | LANDLOCK_ACCESS_FS_TRUNCATE |
                  LANDLOCK_ACCESS_FS_IOCTL_DEV;
    struct landlock_path_beneath_attr attr = {
        .allowed_access = rights, .parent_fd = target
    };
    if (syscall(SYS_landlock_add_rule, fd, LANDLOCK_RULE_PATH_BENEATH, &attr, 0)) fail();
    close(target);
}

/* A child cannot escape the process group used by cancellation or attach
 * to a sibling runtime process. Landlock ABI 6 additionally confines signals.
 */
#define DENY_SYSCALL(n) BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, (n), 0, 1), \
    BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ERRNO | EPERM)
static void confine_process(void) {
    struct sock_filter filter[] = {
        BPF_STMT(BPF_LD|BPF_W|BPF_ABS, offsetof(struct seccomp_data, nr)),
        DENY_SYSCALL(SYS_setsid),
        DENY_SYSCALL(SYS_setpgid),
        DENY_SYSCALL(SYS_ptrace),
        DENY_SYSCALL(SYS_process_vm_readv),
        DENY_SYSCALL(SYS_process_vm_writev),
#ifdef SYS_pidfd_getfd
        DENY_SYSCALL(SYS_pidfd_getfd),
#endif
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ALLOW),
    };
    struct sock_fprog program = {.len = sizeof(filter)/sizeof(filter[0]), .filter = filter};
    if (prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &program)) fail();
}

int main(int argc, char **argv) {
    const uint64_t read = LANDLOCK_ACCESS_FS_READ_FILE | LANDLOCK_ACCESS_FS_READ_DIR;
    const uint64_t execute = read | LANDLOCK_ACCESS_FS_EXECUTE;
    int abi = syscall(SYS_landlock_create_ruleset, NULL, 0, LANDLOCK_CREATE_RULESET_VERSION);
    if (abi < 3) fail(); /* ABI 3 includes file truncation. */
    uint64_t rights = (1ULL << 15) - 1;
    if (abi >= 5) rights |= LANDLOCK_ACCESS_FS_IOCTL_DEV;
    /* The versioned structure is extended by the kernel. Avoid relying on
     * the build distribution's header version for the optional signal scope.
     */
    struct { uint64_t fs, net, scoped; } rules = {
        .fs = rights, .scoped = abi >= 6 ? LANDLOCK_SCOPE_SIGNAL : 0
    };
    int fd = syscall(SYS_landlock_create_ruleset, &rules, abi >= 6 ? sizeof(rules) : sizeof(uint64_t), 0);
    if (fd < 0 || prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)) fail();
    const char *system[] = {"/usr", "/bin", "/sbin", "/lib", "/lib64",
        "/etc/ssl", "/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf",
        "/etc/passwd", "/etc/group", "/etc/localtime", "/etc/os-release",
        "/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
        "/etc/ca-certificates", "/etc/ca-certificates.conf", "/etc/gai.conf",
        "/dev/urandom", "/dev/random", NULL};
    for (int i=0; system[i]; i++) rule(fd, system[i], execute, 1);
    rule(fd, "/dev/null", LANDLOCK_ACCESS_FS_READ_FILE|LANDLOCK_ACCESS_FS_WRITE_FILE, 0);
    int i=1;
    for (; i<argc && strcmp(argv[i],"--"); i+=2) {
        if (i+1>=argc) fail();
        uint64_t allow;
        if (!strcmp(argv[i],"rw")) allow=rights;
        else if (!strcmp(argv[i],"ro")) allow=read;
        else if (!strcmp(argv[i],"rx")) allow=execute;
        else fail();
        rule(fd, argv[i+1], allow, 0);
    }
    if (i+1>=argc) fail();
    if (syscall(SYS_landlock_restrict_self, fd, 0)) fail();
    close(fd);
    confine_process();
    execv(argv[i+1], argv+i+1);
    fail();
}
