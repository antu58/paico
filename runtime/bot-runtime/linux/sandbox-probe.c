/* Linux-only fixture, never installed in the service image. */
#define _GNU_SOURCE
#include <assert.h>
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <unistd.h>

#define DENIED(call, error) do { errno = 0; assert((call) == -1 && errno == (error)); } while (0)

static void boundary(const char *outside) {
    /* setsid would succeed here without the filter; we aren't a group leader. */
    assert(getpgrp() != getpid());
    DENIED(setsid(), EPERM);
    DENIED(setpgid(1, 0), EPERM);
    DENIED(setpgid(0, 1), EPERM);
    DENIED(setpgid(getpid(), 0), EPERM);
    DENIED(setpgid(0, getpid()), EPERM);
    DENIED(syscall(SYS_setpgid, 1UL << 32, 0UL), EPERM);
    DENIED(syscall(SYS_setpgid, 0UL, 1UL << 32), EPERM);
    DENIED(syscall(SYS_ptrace, 0, 0, 0, 0), EPERM);
    DENIED(syscall(SYS_process_vm_readv, getpid(), NULL, 0, NULL, 0, 0), EPERM);
    DENIED(syscall(SYS_process_vm_writev, getpid(), NULL, 0, NULL, 0, 0), EPERM);
    DENIED(open(outside, O_RDONLY), EACCES);
    DENIED(open(outside, O_WRONLY), EACCES);
    assert(setpgid(0, 0) == 0 && getpgrp() == getpid());
    char buf[64];
    ssize_t n = read(STDIN_FILENO, buf, sizeof(buf));
    assert(n > 0 && write(STDOUT_FILENO, buf, n) == n);
}

int main(int argc, char **argv) {
    assert(argc >= 2);
    if (!strcmp(argv[1], "boundary")) {
        boundary(argv[2]);
        return 37;
    }
    int agy = !strcmp(argv[1], "--output-format");
    /* Neither group signals nor a cooperative CLI can clean up this tree. */
    signal(SIGTERM, SIG_IGN);
    signal(SIGINT, SIG_IGN);
    int ready[2];
    assert(pipe(ready) == 0);
    pid_t wrapper = getppid(), leader = getpid(), child = fork();
    assert(child >= 0);
    if (child == 0) {
        assert(setpgid(0, 0) == 0);
        child = getpid();
        pid_t grandchild = fork();
        assert(grandchild >= 0);
        if (grandchild == 0) {
            assert(setpgid(0, 0) == 0 && getpgrp() == getpid());
            int fd = STDOUT_FILENO;
            if (agy || !strcmp(argv[1], "exec")) {
                assert(chdir(getenv("HOME")) == 0);
                fd = open("tree", O_WRONLY | O_CREAT | O_EXCL, 0600);
                assert(fd >= 0);
            }
            assert(dprintf(fd, "[%d,%d,%d,%d]\n", wrapper, leader, child, getpid()) > 0);
            if (agy) {
                fputs("private fixture diagnostic\nWaiting for auth", stderr);
                usleep(25000);
                fputs("entication (timeout 60s) https://example.invalid/private", stderr);
            }
            assert(write(ready[1], "x", 1) == 1);
            if (!strcmp(argv[1], "orphan")) return 0;
        } else if (!strcmp(argv[1], "orphan")) return 0;
    } else if (!strcmp(argv[1], "orphan")) {
        assert(waitpid(child, NULL, 0) == child);
    } else if (!strcmp(argv[1], "exit")) {
        char byte;
        assert(read(ready[0], &byte, 1) == 1);
        return 43;
    }
    for (;;) pause();
}
