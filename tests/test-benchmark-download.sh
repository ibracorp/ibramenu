#!/bin/bash
# Regression test: the benchmarks run as root, so their script is downloaded
# over HTTPS only, and nothing runs when the download fails.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

failed=0
fail() {
    echo "FAIL  $1"
    failed=1
}

# platform/ is IBRAMENU 3, on the branch v3. Its test scripts talk to servers
# that they start on this machine, and its own checks cover its downloads.
if grep -rnE '(curl|wget)[^|#]*[ "]yabs\.sh|(curl|wget) [^|]*http://' "$repo_root" --include='*.sh' --exclude-dir=tests --exclude-dir=platform; then
    fail "a script downloads without HTTPS"
fi

# Stands in for curl: notes how it was called and "downloads" a script that
# says which options it got.
cat >"$stubs/curl" <<EOF
#!/bin/bash
echo "\$*" >>"$sandbox/calls"
[ -e "$sandbox/offline" ] && exit 6
while [ \$# -gt 0 ]; do
    [ "\$1" = -o ] && echo 'echo "benchmark ran with: \$*"' >"\$2"
    shift
done
EOF

count=0
while IFS= read -r -d '' script; do
    count=$((count + 1))
    name="$(basename "$script" .sh)"
    grep -q '^run_benchmark' "$script" || { fail "$name does not use the shared download"; continue; }
    expected="$(sed -n 's/^run_benchmark *//p' "$script")"

    rm -f "$sandbox/calls" "$sandbox/offline"
    output="$(cd "$(dirname "$script")" && PATH="$stubs:$PATH" bash "$script" 2>&1)"
    grep -qx "benchmark ran with: $expected" <<<"$output" || fail "$name does not run the benchmark with its options"
    grep -q -- "--proto =https --proto-redir =https .*https://yabs.sh" "$sandbox/calls" ||
        fail "$name accepts a download without HTTPS: $(cat "$sandbox/calls" 2>/dev/null)"

    touch "$sandbox/offline"
    output="$(cd "$(dirname "$script")" && PATH="$stubs:$PATH" bash "$script" 2>&1)"
    grep -q "benchmark ran" <<<"$output" && fail "$name runs something although the download failed"
    grep -q "Couldn't download the benchmark script" <<<"$output" || fail "$name does not explain a failed download"
done < <(find "$app_root/MenuOptions" -path '*Submenu Benchmarks*' -name '*.sh' -print0)
[ "$count" -eq 5 ] || fail "expected 5 benchmark options, found $count"

[ "$failed" -eq 0 ] && echo "ok    the $count benchmarks download their script over HTTPS only"
exit "$failed"
