/* Unprivileged, inherited filesystem boundary for external CLI processes.
 * Never fall back to an unrestricted exec when Landlock is unavailable.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/landlock.h>
#include <linux/seccomp.h>
#include <signal.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/wait.h>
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

/* Compare the full seccomp arguments, not just the pid_t low words. Only
 * setpgid(0, 0) is needed by the code-mode host. Reject alternate syscall
 * ABIs that would otherwise bypass the native syscall-number checks. */
#if defined(__aarch64__)
#define NATIVE_ARCH AUDIT_ARCH_AARCH64
#elif defined(__x86_64__)
#define NATIVE_ARCH AUDIT_ARCH_X86_64
#else
#error Unsupported sandbox architecture
#endif
#define REQUIRE_ZERO(offset) BPF_STMT(BPF_LD|BPF_W|BPF_ABS, (offset)), \
    BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, 0, 1, 0), \
    BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ERRNO | EPERM)
#define DENY_SYSCALL(n) BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, (n), 0, 1), \
    BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ERRNO | EPERM)
static void confine_process(void) {
    struct sock_filter filter[] = {
        BPF_STMT(BPF_LD|BPF_W|BPF_ABS, offsetof(struct seccomp_data, arch)),
        BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, NATIVE_ARCH, 1, 0),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ERRNO | EPERM),
        BPF_STMT(BPF_LD|BPF_W|BPF_ABS, offsetof(struct seccomp_data, nr)),
#ifdef __X32_SYSCALL_BIT
        BPF_JUMP(BPF_JMP|BPF_JSET|BPF_K, __X32_SYSCALL_BIT, 0, 1),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ERRNO | EPERM),
#endif
        DENY_SYSCALL(SYS_setsid),
        DENY_SYSCALL(SYS_ptrace),
        DENY_SYSCALL(SYS_process_vm_readv),
        DENY_SYSCALL(SYS_process_vm_writev),
#ifdef SYS_pidfd_getfd
        DENY_SYSCALL(SYS_pidfd_getfd),
#endif
        BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, SYS_setpgid, 1, 0),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ALLOW),
        REQUIRE_ZERO(offsetof(struct seccomp_data, args[0])),
        REQUIRE_ZERO(offsetof(struct seccomp_data, args[0])+4),
        REQUIRE_ZERO(offsetof(struct seccomp_data, args[1])),
        REQUIRE_ZERO(offsetof(struct seccomp_data, args[1])+4),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ALLOW),
    };
    struct sock_fprog program = {.len = sizeof(filter)/sizeof(filter[0]), .filter = filter};
    if (prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &program)) fail();
}

/* Only the trusted, single-threaded supervisor reads procfs. Direct children
 * cannot have their PIDs reused until we wait for them. Killing one layer
 * reparents the next to us, irrespective of process groups. Rescan until
 * waitpid says ECHILD, not until a potentially racing procfs scan is empty. */
static void kill_children(FILE *children) {
    rewind(children);
    int pid;
    while (fscanf(children, "%d", &pid) == 1)
        if (pid > 0) kill(pid, SIGKILL);
}

static void supervise(void) {
    sigset_t events, original;
    sigemptyset(&events);
    sigaddset(&events, SIGCHLD);
    sigaddset(&events, SIGTERM);
    sigaddset(&events, SIGINT);
    sigaddset(&events, SIGALRM);
    if (sigprocmask(SIG_BLOCK, &events, &original) ||
        prctl(PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)) fail();
    if (signal(SIGCHLD, SIG_DFL) == SIG_ERR || signal(SIGTERM, SIG_DFL) == SIG_ERR ||
        signal(SIGINT, SIG_DFL) == SIG_ERR || signal(SIGALRM, SIG_DFL) == SIG_ERR) fail();
    FILE *children = fopen("/proc/thread-self/children", "re");
    if (!children) fail();
    pid_t leader = fork();
    if (leader < 0) fail();
    if (!leader) {
        fclose(children);
        if (sigprocmask(SIG_SETMASK, &original, NULL)) fail();
        return;
    }
    /* Never dump the supervisor's argv or environment when mirroring a
     * crashing child. The forked CLI retains its original dump policy. */
    prctl(PR_SET_DUMPABLE, 0, 0, 0, 0);
    int status, result = 0, cancelled = 0, draining = 0;
    for (;;) {
        pid_t pid = waitpid(-1, &status, WNOHANG | __WALL);
        if (pid > 0) {
            if (pid == leader) {
                result = status;
                leader = -1;
                draining = 1;
            }
            continue;
        }
        if (pid < 0) {
            if (errno == EINTR) continue;
            if (errno == ECHILD) break;
            fail();
        }
        if (draining) kill_children(children);
        const struct timespec retry = {.tv_nsec = 20000000};
        int sig = sigtimedwait(&events, NULL, draining ? &retry : NULL);
        if ((sig == SIGTERM || sig == SIGINT) && !cancelled && !draining) {
            cancelled = sig;
            kill(leader, sig);
            alarm(1); /* Bound graceful shutdown even if the CLI ignores TERM. */
        } else if (sig == SIGALRM && cancelled) draining = 1;
    }
    int sig = cancelled ? cancelled : WIFSIGNALED(result) ? WTERMSIG(result) : 0;
    if (!sig) _exit(WEXITSTATUS(result));
    /* Preserve signal termination for waiters (including Node and Go). */
    signal(sig, SIG_DFL);
    sigemptyset(&events);
    sigaddset(&events, sig);
    sigprocmask(SIG_UNBLOCK, &events, NULL);
    raise(sig);
    _exit(128 + sig);
}

int main(int argc, char **argv) {
    supervise();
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
