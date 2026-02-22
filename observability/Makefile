CLANG         ?= clang
CC            ?= gcc
BPF_CFLAGS    := -g -O2 -target bpf -D__TARGET_ARCH_x86
DAEMON_CFLAGS := -O2 -Wall -Wextra
LIBBPF_LIBS   ?= -lbpf

# If building inside Nix, these are injected via makeFlags in monitor-daemon.nix
# LIBBPF_INCLUDES ?= /usr/include
# LIBBPF_LIBS     ?= -lbpf

DAEMON_INCLUDES := -I. $(if $(LIBBPF_INCLUDES),-I$(LIBBPF_INCLUDES),)

.PHONY: all clean

all: syscall-monitor.bpf.o monitor-daemon

# Compile the eBPF kernel-side program to a BPF ELF object
syscall-monitor.bpf.o: syscall-monitor.bpf.c syscall-monitor.h
	$(CLANG) $(BPF_CFLAGS) \
		-I/usr/include/$(shell uname -m)-linux-gnu \
		-c $< -o $@

# Compile the userspace daemon, linked against libbpf
monitor-daemon: monitor-daemon.c syscall-monitor.h
	$(CC) $(DAEMON_CFLAGS) $(DAEMON_INCLUDES) \
		-o $@ $< \
		$(if $(LIBBPF_LIBS),$(LIBBPF_LIBS),-lbpf)

clean:
	rm -f syscall-monitor.bpf.o monitor-daemon
