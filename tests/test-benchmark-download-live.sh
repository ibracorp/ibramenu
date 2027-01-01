#!/bin/bash
# Downloads the benchmark script the way the menu does, over HTTPS only, and
# checks that a script arrives. The benchmark itself is not run.
#
# Needs bash, curl, the internet and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

# Takes the place of running the download: shows its first line and its size.
mkdir "$sandbox/show"
# shellcheck disable=SC2016
printf '#!/bin/sh\nhead -n 1 "$1"\necho "lines: $(wc -l <"$1")"\n' >"$sandbox/show/bash"
chmod +x "$sandbox/show/bash"

for attempt in 1 2 3; do
    output="$(PATH="$sandbox/show:$PATH" /bin/bash -c "source '$app_root/ibrafunc.sh' && run_benchmark" 2>&1 || true)"
    if grep -q '^#!/bin/bash' <<<"$output" && [ "$(sed -n 's/^lines: //p' <<<"$output")" -gt 100 ]; then
        echo "ok    the benchmark script arrives over HTTPS ($(sed -n 's/^lines: //p' <<<"$output") lines)"
        exit 0
    fi
    [ "$attempt" -lt 3 ] && sleep 10
done
echo "FAIL  the benchmark script does not arrive over HTTPS: $output"
exit 1
