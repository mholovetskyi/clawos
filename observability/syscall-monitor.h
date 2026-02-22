#ifndef SYSCALL_MONITOR_H
#define SYSCALL_MONITOR_H

#include <linux/types.h>

#define TASK_COMM_LEN 16
#define MAX_ARGS      4

/*
 * syscall_event — written to the eBPF ring buffer for each monitored syscall.
 * Consumed by monitor-daemon in userspace and serialized to JSON.
 */
struct syscall_event {
    __u64 timestamp_ns;          /* ktime_get_ns() at syscall entry */
    __u32 pid;                   /* thread group ID (userspace PID) */
    __u32 tgid;                  /* thread ID */
    __u32 syscall_nr;            /* syscall number (e.g. 2 = SYS_open) */
    __u32 agent_idx;             /* index into watched_pids map (identifies agent) */
    __s64 args[MAX_ARGS];        /* first 4 syscall arguments */
    char  comm[TASK_COMM_LEN];   /* process name, e.g. "node", "firecracker" */
};

#endif /* SYSCALL_MONITOR_H */
