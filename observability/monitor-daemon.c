/*
 * ClawOS eBPF syscall monitor daemon.
 *
 * Loads syscall-monitor.bpf.o into the kernel, maintains the watched_pids
 * and watched_syscalls BPF maps, reads ring buffer events, and emits them
 * as newline-delimited JSON to a JSONL log file.
 *
 * Phase 3: also emits CEF-formatted syslog lines when CLAWOS_CEF_OUTPUT=syslog,
 * enabling SIEM integration via rsyslog (see nix/modules/siem.nix).
 *
 * Usage: monitor-daemon [--output-dir DIR] [--launcher-url URL]
 *
 * Environment variables (override CLI flags):
 *   CLAWOS_BPF_OBJECT    path to syscall-monitor.bpf.o
 *   CLAWOS_OUTPUT_DIR    directory for JSONL event files
 *   CLAWOS_LAUNCHER_URL  vm-launcher URL for PID sync
 *   CLAWOS_CEF_OUTPUT    set to "syslog" to also emit CEF lines via syslog(3)
 */

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <signal.h>
#include <time.h>
#include <errno.h>
#include <syslog.h>
#include <sys/stat.h>
#include <sys/syscall.h>

#include <bpf/libbpf.h>
#include <bpf/bpf.h>

/* Phase 1 syscall set to monitor (x86_64 numbers) */
static const __u32 watched_syscall_nrs[] = {
    59,   /* SYS_execve     — process execution */
    257,  /* SYS_openat     — file open */
    42,   /* SYS_connect    — network connection */
    0,    /* SYS_read       — file/socket read */
    1,    /* SYS_write      — file/socket write */
    9,    /* SYS_mmap       — memory mapping */
    56,   /* SYS_clone      — thread/process creation */
    62,   /* SYS_kill       — signal sending */
};
#define N_WATCHED_SYSCALLS (sizeof(watched_syscall_nrs) / sizeof(watched_syscall_nrs[0]))

/* Syscall name lookup for JSON output */
static const char *syscall_name(__u32 nr) {
    switch (nr) {
    case 0:   return "read";
    case 1:   return "write";
    case 9:   return "mmap";
    case 42:  return "connect";
    case 56:  return "clone";
    case 59:  return "execve";
    case 62:  return "kill";
    case 257: return "openat";
    default:  return "unknown";
    }
}

/* State */
static volatile int running = 1;
static FILE *log_file = NULL;
static int watched_pids_fd = -1;
static int watched_syscalls_fd = -1;
static int cef_syslog_enabled = 0; /* set when CLAWOS_CEF_OUTPUT=syslog */

/* Agent registry (populated from vm-launcher /vms) */
#define MAX_AGENTS 64
static struct {
    char   name[64];
    __u32  idx;
    int    pid;       /* Firecracker process PID */
} agents[MAX_AGENTS];
static int n_agents = 0;

static void handle_signal(int sig) {
    (void)sig;
    running = 0;
}

/* Write a syscall event as a JSON line to the log file */
static int handle_event(void *ctx, void *data, size_t size) {
    (void)ctx;
    if (size < sizeof(struct {
        __u64 ts; __u32 pid; __u32 tgid; __u32 nr; __u32 idx;
        __s64 args[4]; char comm[16];
    })) return 0;

    /* Parse event using field offsets matching syscall-monitor.h */
    unsigned char *e = (unsigned char *)data;
    __u64 ts         = *(__u64 *)(e + 0);
    __u32 pid        = *(__u32 *)(e + 8);
    __u32 nr         = *(__u32 *)(e + 16);
    __u32 agent_idx  = *(__u32 *)(e + 20);
    __s64 *args      = (__s64 *)(e + 24);
    char  *comm      = (char *)(e + 56);

    /* Resolve agent name from idx */
    const char *agent_name = "unknown";
    for (int i = 0; i < n_agents; i++) {
        if (agents[i].idx == agent_idx) {
            agent_name = agents[i].name;
            break;
        }
    }

    if (log_file) {
        fprintf(log_file,
            "{\"agent_id\":\"%s\",\"pid\":%u,\"comm\":\"%.*s\","
            "\"syscall\":\"%s\",\"syscall_nr\":%u,"
            "\"args\":[%lld,%lld,%lld,%lld],\"ts_ns\":%llu}\n",
            agent_name, pid, 15, comm,
            syscall_name(nr), nr,
            (long long)args[0], (long long)args[1],
            (long long)args[2], (long long)args[3],
            (unsigned long long)ts);
        fflush(log_file);
    }

    /* Phase 3: emit CEF line to syslog for SIEM forwarding.
     * Format: CEF:0|ClawOS|AgentVM|1.0|<nr>|<syscall>|3|agent=<id> pid=<n> comm=<c>
     * Severity 3 (Low) is used for informational audit events. */
    if (cef_syslog_enabled) {
        syslog(LOG_INFO,
            "CEF:0|ClawOS|AgentVM|1.0|%u|%s|3|"
            "agent=%s pid=%u comm=%.*s",
            nr, syscall_name(nr),
            agent_name, pid, 15, comm);
    }
    return 0;
}

/* Sync watched_pids map from vm-launcher (simplified: reads from a PID file)
 * Full HTTP-based sync would require libcurl; for Phase 1 we read a PID file
 * written by vm-launcher at /run/clawos/vm-pids.json */
static void sync_pids_from_file(const char *pid_file_path) {
    /* Placeholder: in Phase 1 the vm-launcher writes a simple PID list file.
     * Full JSON parsing would be added in Phase 2. */
    FILE *f = fopen(pid_file_path, "r");
    if (!f) return;

    char line[256];
    int idx = 0;
    while (fgets(line, sizeof(line), f) && idx < MAX_AGENTS) {
        /* Format: name pid\n */
        char name[64];
        int  pid;
        if (sscanf(line, "%63s %d", name, &pid) == 2) {
            __u32 k = (__u32)pid;
            __u32 v = (__u32)idx;
            bpf_map_update_elem(watched_pids_fd, &k, &v, BPF_ANY);
            strncpy(agents[idx].name, name, 63);
            agents[idx].idx = idx;
            agents[idx].pid = pid;
            idx++;
        }
    }
    n_agents = idx;
    fclose(f);
}

int main(int argc, char **argv) {
    const char *bpf_object_path = getenv("CLAWOS_BPF_OBJECT");
    const char *output_dir      = getenv("CLAWOS_OUTPUT_DIR");
    const char *pid_file        = "/run/clawos/vm-pids.txt";

    if (!bpf_object_path) bpf_object_path = "syscall-monitor.bpf.o";
    if (!output_dir)      output_dir      = "/var/log/clawos/ebpf";

    /* Parse simple CLI args */
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--output-dir") == 0 && i+1 < argc)
            output_dir = argv[++i];
        else if (strcmp(argv[i], "--bpf-object") == 0 && i+1 < argc)
            bpf_object_path = argv[++i];
    }

    /* Phase 3: CEF syslog output */
    const char *cef_output = getenv("CLAWOS_CEF_OUTPUT");
    if (cef_output && strcmp(cef_output, "syslog") == 0) {
        cef_syslog_enabled = 1;
        openlog("clawos-monitor", LOG_PID | LOG_NDELAY, LOG_DAEMON);
        fprintf(stderr, "monitor-daemon: CEF syslog output enabled\n");
    }

    /* Open log file */
    mkdir(output_dir, 0750);
    char log_path[512];
    snprintf(log_path, sizeof(log_path), "%s/syscalls.jsonl", output_dir);
    log_file = fopen(log_path, "a");
    if (!log_file) {
        perror("fopen log file");
        return 1;
    }

    fprintf(stderr, "monitor-daemon: loading BPF object %s\n", bpf_object_path);

    /* Load and verify BPF object */
    struct bpf_object *obj = bpf_object__open_file(bpf_object_path, NULL);
    if (libbpf_get_error(obj)) {
        fprintf(stderr, "monitor-daemon: failed to open BPF object: %s\n",
                strerror(errno));
        return 1;
    }

    if (bpf_object__load(obj)) {
        fprintf(stderr, "monitor-daemon: failed to load BPF object: %s\n",
                strerror(errno));
        return 1;
    }

    /* Get map file descriptors */
    watched_pids_fd     = bpf_object__find_map_fd_by_name(obj, "watched_pids");
    watched_syscalls_fd = bpf_object__find_map_fd_by_name(obj, "watched_syscalls");
    int events_fd       = bpf_object__find_map_fd_by_name(obj, "events");

    if (watched_pids_fd < 0 || watched_syscalls_fd < 0 || events_fd < 0) {
        fprintf(stderr, "monitor-daemon: failed to find BPF maps\n");
        return 1;
    }

    /* Populate watched_syscalls map */
    __u8 one = 1;
    for (size_t i = 0; i < N_WATCHED_SYSCALLS; i++) {
        __u32 nr = watched_syscall_nrs[i];
        bpf_map_update_elem(watched_syscalls_fd, &nr, &one, BPF_ANY);
    }

    /* Attach tracepoint program */
    struct bpf_program *prog = bpf_object__find_program_by_name(obj, "handle_sys_enter");
    if (!prog) {
        fprintf(stderr, "monitor-daemon: program 'handle_sys_enter' not found\n");
        return 1;
    }
    struct bpf_link *link = bpf_program__attach(prog);
    if (libbpf_get_error(link)) {
        fprintf(stderr, "monitor-daemon: failed to attach program: %s\n",
                strerror(errno));
        return 1;
    }

    /* Set up ring buffer consumer */
    struct ring_buffer *rb = ring_buffer__new(events_fd, handle_event, NULL, NULL);
    if (!rb) {
        fprintf(stderr, "monitor-daemon: failed to create ring buffer: %s\n",
                strerror(errno));
        return 1;
    }

    signal(SIGINT,  handle_signal);
    signal(SIGTERM, handle_signal);

    fprintf(stderr, "monitor-daemon: running, logging to %s\n", log_path);

    int sync_counter = 0;
    while (running) {
        /* Poll ring buffer for events (100ms timeout) */
        ring_buffer__poll(rb, 100);

        /* Sync watched PIDs from vm-launcher every 5s (50 * 100ms) */
        if (++sync_counter >= 50) {
            sync_pids_from_file(pid_file);
            sync_counter = 0;
        }
    }

    fprintf(stderr, "monitor-daemon: shutting down\n");
    ring_buffer__free(rb);
    bpf_link__destroy(link);
    bpf_object__close(obj);
    if (log_file) fclose(log_file);
    if (cef_syslog_enabled) closelog();
    return 0;
}
