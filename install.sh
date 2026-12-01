#!/bin/sh
# Installs mini from its GitHub releases.
#
#   curl -fsSL https://mini.getfusi.com/install.sh | sh
#
# Environment:
#   MINI_VERSION      version to install, e.g. 0.1.0 or v0.1.0 (default: the latest release).
#                     Pinning an older version is also how you roll back.
#   MINI_INSTALL_DIR  where to put the binary (default: /usr/local/bin if writable, else ~/.local/bin)
#   MINI_RELEASES_URL where releases are downloaded from, over https only (default: https://github.com/getfusi/mini/releases)

set -eu

RELEASES_URL="${MINI_RELEASES_URL:-https://github.com/getfusi/mini/releases}"

main() {
	case "$RELEASES_URL" in
	https://*) ;;
	*) die "MINI_RELEASES_URL must start with https://, got $RELEASES_URL" ;;
	esac
	need tar
	fetcher=$(detect_fetcher)
	os=$(detect_os)
	arch=$(detect_arch)
	tmp=$(mktemp -d)
	new=
	trap 'rm -rf "$tmp"; [ -z "$new" ] || rm -f "$new"' EXIT INT TERM

	version=$(resolve_version)
	dir=$(install_dir)
	archive="mini_${version}_${os}_${arch}.tar.gz"
	base="$RELEASES_URL/download/v$version"

	say "Downloading mini $version for $os/$arch"
	download "$base/$archive" "$tmp/$archive"
	download "$base/checksums.txt" "$tmp/checksums.txt"
	verify_checksum "$tmp" "$archive"

	tar -xzf "$tmp/$archive" -C "$tmp" mini
	mkdir -p "$dir"
	# Moving a fresh file into place replaces a running mini without "text file busy". mktemp
	# creates the staging file itself, so a symlink planted under a fixed name is never followed.
	new=$(mktemp "$dir/.mini.XXXXXX")
	cp "$tmp/mini" "$new"
	chmod 755 "$new"
	mv -f "$new" "$dir/mini"

	say "Installed mini $version to $dir/mini"
	path_hint "$dir"
	say "Run \`mini init\` to set it up."
}

say() {
	printf '%s\n' "$*" >&2
}

die() {
	say "mini install: $*"
	exit 1
}

need() {
	command -v "$1" >/dev/null 2>&1 || die "needs '$1', which isn't installed"
}

detect_os() {
	case "$(uname -s)" in
	Darwin) echo darwin ;;
	Linux) echo linux ;;
	*) die "no mini build for $(uname -s); macOS and Linux are supported" ;;
	esac
}

detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo amd64 ;;
	arm64 | aarch64) echo arm64 ;;
	*) die "no mini build for $(uname -m); amd64 and arm64 are supported" ;;
	esac
}

resolve_version() {
	if [ -n "${MINI_VERSION:-}" ]; then
		echo "${MINI_VERSION#v}"
		return
	fi
	# /releases/latest redirects to /releases/tag/vX.Y.Z and never points at a prerelease.
	# Following the redirect avoids the API's rate limit for anonymous callers.
	# BusyBox sh doesn't apply set -e inside $(...); final_status_and_url has already said why.
	response=$(final_status_and_url "$RELEASES_URL/latest") || exit 1
	status=${response%% *}
	tag=${response#* }
	tag=${tag##*/tag/}
	case "$status" in
	2??) ;;
	404) die "no release found at $RELEASES_URL (HTTP 404)" ;;
	*) die "couldn't find the latest release at $RELEASES_URL (HTTP $status)" ;;
	esac
	case "$tag" in
	v[0-9]*) echo "${tag#v}" ;;
	*) die "couldn't find the latest release at $RELEASES_URL (no release published yet?)" ;;
	esac
}

install_dir() {
	if [ -n "${MINI_INSTALL_DIR:-}" ]; then
		echo "$MINI_INSTALL_DIR"
	elif [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
		echo /usr/local/bin
	else
		[ -n "${HOME:-}" ] || die "HOME isn't set; set MINI_INSTALL_DIR"
		echo "$HOME/.local/bin"
	fi
}

detect_fetcher() {
	if command -v curl >/dev/null 2>&1; then
		echo curl
	elif command -v wget >/dev/null 2>&1; then
		echo wget
	else
		die "needs curl or wget"
	fi
}

final_status_and_url() {
	log="$tmp/response.log"
	if [ "$fetcher" = curl ]; then
		# No -f: a 404 is the server's answer to report, unlike a failure to connect.
		curl -sSLI --proto '=https' --tlsv1.2 -o /dev/null -w '%{http_code} %{url_effective}' "$1" 2>"$log" ||
			die "couldn't reach $1: $(last_line "$log")"
		return
	fi
	# BusyBox wget exits 1 for an HTTP error and a failed connection alike; only -S's status lines differ.
	wget -S --spider "$1" 2>"$log" || true
	refuse_http_redirect "$log"
	status=$(sed -n 's/^ *HTTP\/[0-9.]* \([0-9][0-9]*\).*/\1/p' "$log" | tail -n 1)
	[ -n "$status" ] || die "couldn't reach $1: $(last_line "$log")"
	# -S indents the server's headers; GNU wget also logs "Location: URL [following]" unindented.
	echo "$status $(sed -n 's/^  *[Ll]ocation: *//p' "$log" | tail -n 1 | tr -d '\r')"
}

download() {
	log="$tmp/download.log"
	if [ "$fetcher" = curl ]; then
		curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1" 2>"$log" || die "download failed: $1: $(last_line "$log")"
		return
	fi
	wget -S -O "$2" "$1" 2>"$log" || { refuse_http_redirect "$log"; die "download failed: $1: $(last_line "$log")"; }
	refuse_http_redirect "$log"
}

# BusyBox wget has no --https-only, so wget's redirects are checked after the fact, before the file is used.
refuse_http_redirect() {
	if grep -qi '^ *location: *http:' "$1"; then
		die "refused a redirect to an http:// URL; mini is downloaded over https only"
	fi
}

last_line() {
	grep -v '^ *$' "$1" | tail -n 1
}

verify_checksum() {
	expected=$(awk -v f="$2" '$2 == f { print $1 }' "$1/checksums.txt")
	[ -n "$expected" ] || die "checksums.txt has no entry for $2"
	if command -v sha256sum >/dev/null 2>&1; then
		actual=$(sha256sum "$1/$2" | awk '{ print $1 }')
	elif command -v shasum >/dev/null 2>&1; then
		actual=$(shasum -a 256 "$1/$2" | awk '{ print $1 }')
	else
		die "needs sha256sum or shasum to verify the download"
	fi
	[ "$actual" = "$expected" ] || die "checksum mismatch for $2 (expected $expected, got $actual)"
}

path_hint() {
	case ":$PATH:" in
	*":$1:"*) ;;
	*) say "$1 isn't on your PATH. Add it, e.g.: export PATH=\"$1:\$PATH\"" ;;
	esac
}

main "$@"
