#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
#
# microvm-interop.sh <kernel image> <go test -run pattern>...: run interop
# tests in virtme-ng micro-VMs (QEMU/KVM) booted with the given kernel,
# with a Docker daemon of their own inside the guest, one boot for each
# pattern (CI gives each pattern a runner of its own: kernel-mrp.yml):
# nothing is torn down (the kernel's teardown of a bridge with an
# MRP instance can hang on RTNL) and no ring of a test keeps running into
# the next. For peers that need a
# kernel feature the host does not have: microchip-ung/mrp needs bridge MRP
# without switchdev (scripts/mrp-kernel.sh). The guest shares the host's
# file system read-only; the images (make interop-images), otfnode and the
# test binary are prepared here and loaded there. Results go to
# PROFINET_INTEROP_RESULTS (default interop-results).
set -euo pipefail
kernel=$1
shift
results=$(realpath -m "${PROFINET_INTEROP_RESULTS:-interop-results}")
mkdir -p "$results"
out=$(mktemp -d)
export GOWORK=off
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$out/otfnode" ./interop/otfnode
go test -c -tags interop -o "$out/interop.test" ./interop
docker build -q -t go-profinet-interop-runner:dev interop/runner >/dev/null
docker save -o "$out/images.tar" go-profinet-interop-runner:dev \
    profinet-interop-mrp:dev profinet-interop-umrp:dev profinet-interop-scapy:dev profinet-interop-tshark:dev
cat > "$out/guest.sh" <<GUEST
set -e
echo "guest kernel \$(uname -r)"
# Diagnostics of a hang: the kernel reports tasks blocked for 20 s, and
# every minute the tasks in uninterruptible sleep are listed with their
# kernel stacks.
sysctl -qw kernel.hung_task_timeout_secs=20 kernel.hung_task_panic=0 2>/dev/null || true
( while sleep 60; do
    for p in \$(ps -eo pid=,stat= | awk '\$2 ~ /^D/ {print \$1}'); do
        echo "blocked \$p: \$(cat /proc/\$p/cmdline | tr '\\0' ' ')"; cat /proc/\$p/stack 2>/dev/null
    done
    for p in \$(pgrep -x 'mrp_server|mrp|ip|dockerd|containerd-shim-runc-v2' 2>/dev/null); do
        if grep -q . /proc/\$p/stack 2>/dev/null && ! grep -qE 'ep_poll|do_select|hrtimer_nanosleep|futex|do_wait|pipe_read' /proc/\$p/stack; then
            echo "task \$p \$(cat /proc/\$p/comm) \$(awk '{print \$3}' /proc/\$p/stat):"; cat /proc/\$p/stack
        fi
    done
    dmesg -c 2>/dev/null | grep -E -A40 'blocked for more than|WARNING:|BUG:|unregister_netdevice|waiting for' || true
done ) &
mountpoint -q /sys/fs/cgroup || mount -t cgroup2 none /sys/fs/cgroup
d=\$(mktemp -d)
mount -t tmpfs -o size=6G tmpfs "\$d"
export DOCKER_HOST=unix://\$d/docker.sock DOCKER_CONFIG=\$d/cli
dockerd --data-root "\$d/data" --exec-root "\$d/exec" --pidfile "\$d/docker.pid" -H "\$DOCKER_HOST" \
    --iptables=false --ip6tables=false --bridge=none --storage-driver overlay2 >"\$d/dockerd.log" 2>&1 &
for i in \$(seq 60); do docker info >/dev/null 2>&1 && break; sleep 1; done
docker info >/dev/null || { tail -n 40 "\$d/dockerd.log"; exit 1; }
docker load -q -i $out/images.tar
docker run --rm --network none --cap-add NET_ADMIN --cap-add NET_RAW profinet-interop-mrp:dev kernel-mrp ||
    { echo "the guest kernel does not take an MRP instance"; exit 1; }
cd $PWD/interop
PROFINET_INTEROP_OTFNODE=$out/otfnode PROFINET_INTEROP_RESULTS=$results PROFINET_INTEROP_KEEP_CONTAINERS=1 \
    $out/interop.test -test.count=1 -test.timeout=20m -test.v -test.run "\$1" 2>&1 | tee $out/test.log
grep -q '^PASS\$' $out/test.log && echo MICROVM-OK
GUEST
# boot runs one micro-VM for the pattern $1; its console goes to $out/log.
boot() {
    status=0
    # --verbose keeps the guest kernel's console: a guest that never reaches
    # guest.sh otherwise leaves no trace at all.
    vng --verbose --run "$kernel" --root / --user root --memory 8G --cpus "$(nproc)" \
        --rwdir "$out" --rwdir "$results" \
        --exec "bash $out/guest.sh '$1'" 2>&1 | tee "$out/log" || status=${PIPESTATUS[0]}
}
# hoststate prints what the host looks like after a failed micro-VM.
hoststate() {
    echo "::group::host state after the failed micro-VM: $1"
    free -m || true
    pgrep -a 'qemu|virtiofsd' || echo "no qemu or virtiofsd left"
    sudo -n dmesg 2>/dev/null | tail -n 60 || true
    echo "::endgroup::"
}
# A micro-VM whose guest never ran guest.sh failed before any test did:
# QEMU on the hosted runners has crashed while the guest enumerated its PCI
# devices (qemu-system-x86_64 segfault, vng exit status 255). Such a boot
# is retried, at most boots times in all; a guest that ran guest.sh is
# never retried, so a test that fails fails the run.
boots=3
failed=()
for run in "$@"; do
    for attempt in $(seq "$boots"); do
        echo "::group::micro-VM: $run (boot $attempt of at most $boots)"
        start=$(date +%s)
        boot "$run"
        echo "micro-VM run took $(( $(date +%s) - start )) s, vng exit status $status"
        echo "::endgroup::"
        grep -q MICROVM-OK "$out/log" && break
        if grep -q '^guest kernel ' "$out/log"; then
            failed+=("$run")
            hoststate "$run"
            break
        fi
        hoststate "$run"
        if [ "$attempt" -lt "$boots" ]; then
            echo "::warning::micro-VM $run: the guest never ran guest.sh (vng exit status $status); booting again"
        else
            echo "::error::micro-VM $run: the guest never ran guest.sh in $boots boots (vng exit status $status)"
            failed+=("$run")
        fi
    done
done
if [ ${#failed[@]} -gt 0 ]; then
    echo "failed: ${failed[*]}" >&2
    exit 1
fi
