// SPDX-License-Identifier: GPL-2.0
//
// ClawOS eBPF syscall monitor.
// Attaches to the raw_syscalls/sys_enter tracepoint and records syscall events
// from watched Firecracker/agent processes into a ring buffer for userspace.
//
// Loaded by monitor-daemon.c via libbpf.

#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>
#include <bpf/bpf_tracing.h>
#include "syscall-monitor.h"

// ── BPF Maps ───────────────────────────────────────────────────────────────

/*
 * Ring buffer for syscall events — userspace polls this via bpf_ringbuf_poll.
 * 4 MB is sufficient for ~16k events before blocking.
 */
struct {
    __uint(type, BPF_MAP_TYPE_RINGBUF);
    __uint(max_entries, 4 * 1024 * 1024);
} events SEC(".maps");

/*
 * watched_pids: maps PID → agent_idx (u32).
 * Populated by monitor-daemon when a new VM is launched.
 * Also includes child PIDs forked by Firecracker.
 * Max 256 entries (one per VM + children).
 */
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 256);
    __type(key, __u32);
    __type(value, __u32);
} watched_pids SEC(".maps");

/*
 * watched_syscalls: maps syscall_nr → 1 (present = watch it).
 * Populated by monitor-daemon at startup with the Phase 1 syscall set.
 * Max 512 entries (Linux has ~450 syscalls on x86_64).
 */
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 512);
    __type(key, __u32);
    __type(value, __u8);
} watched_syscalls SEC(".maps");

// ── eBPF Program ──────────────────────────────────────────────────────────

/*
 * handle_sys_enter — called on every syscall entry for every process.
 * Filters to watched PIDs and watched syscall numbers, then records an event.
 */
SEC("tracepoint/raw_syscalls/sys_enter")
int handle_sys_enter(struct trace_event_raw_sys_enter *ctx)
{
    /* Get PID (userspace view: tgid is what getpid() returns) */
    __u64 pid_tgid = bpf_get_current_pid_tgid();
    __u32 tgid = (__u32)(pid_tgid >> 32);
    __u32 tid  = (__u32)(pid_tgid & 0xFFFFFFFF);

    /* Only process PIDs we're watching */
    __u32 *agent_idx = bpf_map_lookup_elem(&watched_pids, &tgid);
    if (!agent_idx)
        return 0;

    /* Only record the syscalls we care about */
    __u32 syscall_nr = (__u32)ctx->id;
    __u8 *watch = bpf_map_lookup_elem(&watched_syscalls, &syscall_nr);
    if (!watch)
        return 0;

    /* Reserve space in the ring buffer */
    struct syscall_event *event =
        bpf_ringbuf_reserve(&events, sizeof(struct syscall_event), 0);
    if (!event)
        return 0;

    event->timestamp_ns = bpf_ktime_get_ns();
    event->pid          = tgid;
    event->tgid         = tid;
    event->syscall_nr   = syscall_nr;
    event->agent_idx    = *agent_idx;

    /* First 4 syscall arguments */
    event->args[0] = (__s64)ctx->args[0];
    event->args[1] = (__s64)ctx->args[1];
    event->args[2] = (__s64)ctx->args[2];
    event->args[3] = (__s64)ctx->args[3];

    /* Process name (truncated to 15 chars + NUL) */
    bpf_get_current_comm(event->comm, sizeof(event->comm));

    bpf_ringbuf_submit(event, 0);
    return 0;
}

char _license[] SEC("license") = "GPL";
