#!/bin/sh

set -eu

usage() {
	cat >&2 <<'EOF'
usage: scripts/install.sh [--bindir <dir>] [--target <path>]

Defaults:
  bindir: $HOME/.local/bin
  target: <bindir>/orxtr

Environment overrides (forwarded to build.sh):
  GO               Go binary to use (default: go)
  GOOS             Target OS
  GOARCH           Target architecture
  VERSION          Build version to embed
  COMMIT           Git commit to embed
  DATE             Build date (UTC RFC3339) to embed
EOF
	exit 1
}

bindir=${HOME}/.local/bin
target=""

while [ "$#" -gt 0 ]; do
	case "$1" in
	--bindir)
		[ "$#" -ge 2 ] || usage
		bindir="$2"
		shift 2
		;;
	--target)
		[ "$#" -ge 2 ] || usage
		target="$2"
		shift 2
		;;
	-h|--help)
		usage
		;;
	*)
		echo "unknown argument: $1" >&2
		usage
		;;
	esac
done

if [ -z "$target" ]; then
	target="${bindir}/orxtr"
else
	bindir=$(dirname "$target")
fi

script_dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd)
tmp_bin=$(mktemp "${TMPDIR:-/tmp}/orxtr.XXXXXX")
trap 'rm -f "$tmp_bin"' EXIT INT TERM HUP

"$repo_root/scripts/build.sh" --output "$tmp_bin" >/dev/null
mkdir -p "$bindir"
install -m 0755 "$tmp_bin" "$target"
printf '%s\n' "$target"

case ":${PATH:-}:" in
*:"$bindir":*)
	;;
*)
	cat >&2 <<EOF
Warning: $bindir is not on your PATH.
Add this to your shell profile:
  export PATH="$bindir:\$PATH"
EOF
	;;
esac
