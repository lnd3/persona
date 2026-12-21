#!/usr/bin/env bash
# Build persona into one .tar.gz per platform plus release.json, the
# shape hearth takes (hearth's README, "Publishing"; hearth D002).
# Modelled on notevault's build/build.sh. This script only builds: no
# hashing, no signing, no upload. hearth-cinderapps does those: it
# checks out the pushed tag fresh and runs this script
# (`./release.sh publish persona vX.Y.Z` there).
#
#   build/build.sh [--snapshot] [OUT]
#
# OUT defaults to out/persona-<version>; hearth wants the folder named
# <product>-<version>. OUT must be new or empty; nothing in it is
# deleted. Without --snapshot it refuses anything but a clean tree at a
# vX.Y.Z tag. --snapshot builds whatever is checked out as
# v0.0.0-snapshot, which hearth refuses, as it should.
#
# persona has no cgo, so every platform is a plain CGO_ENABLED=0 cross
# build — no zig toolchain needed. Reproducible: -trimpath, -buildid=,
# the commit's time (SOURCE_DATE_EPOCH) instead of the wall clock, and
# tar/gzip with fixed order, owners and mtimes. The same commit
# rebuilds to the same bytes with the same Go version.
#
# The desktop block (hearth D003) asks for a shortcut (plain `persona`
# opens the local UI), an optional start at login in the tray, and a
# clean quit before updates. Linux and macOS archives carry icon.png
# (build/icon.png, drawn by build/icon) for the launcher; Windows takes
# the icon from the exe's resources (cmd/persona/rsrc_windows_*.syso).
# The Windows exe is windowless (-H=windowsgui), as hearth asked of
# notevault (2026-11-29); cmd/persona/console_windows.go reattaches a
# terminal when there is one.
set -euo pipefail

snapshot=0 out=
for a in "$@"; do
  case "$a" in
    --snapshot) snapshot=1 ;;
    -*) echo "unknown option $a" >&2; exit 2 ;;
    *) out=$a ;;
  esac
done

cd "$(dirname "$0")/.."
commit=$(git rev-parse HEAD)
export SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)

if [ $snapshot = 1 ]; then
  version=v0.0.0-snapshot
else
  if [ -n "$(git status --porcelain --ignore-submodules=none --untracked-files=no)" ]; then
    echo "the tree isn't clean; commit first (or use --snapshot)" >&2; exit 1
  fi
  version=$(git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null || true)
  if ! [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "HEAD needs a vX.Y.Z tag (found '${version}'); or use --snapshot" >&2; exit 1
  fi
fi

product=persona bin=persona
[ -n "$out" ] || out=out/$product-$version
if [ "$(basename "$out")" != "$product-$version" ]; then
  echo "note: hearth wants the folder named $product-$version" >&2
fi
# hearth's nine platforms (hearth D002 decision 16).
platforms=(linux-amd64 linux-arm64 linux-arm linux-386
           darwin-amd64 darwin-arm64
           windows-amd64 windows-arm64 windows-386)
if [ -n "${PLATFORMS:-}" ]; then
  [ $snapshot = 1 ] || { echo "PLATFORMS is for snapshots only" >&2; exit 1; }
  read -ra platforms <<< "$PLATFORMS"
fi

mkdir -p "$out"
if [ -n "$(ls -A "$out")" ]; then
  echo "$out isn't empty; remove it yourself or pick another directory" >&2; exit 1
fi
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

files=()
for p in "${platforms[@]}"; do
  goos=${p%-*} goarch=${p#*-}
  exe=$bin; [ $goos = windows ] && exe=$bin.exe
  env=(GOOS=$goos GOARCH=$goarch CGO_ENABLED=0)
  [ $goarch = arm ] && env+=(GOARM=6) # Raspberry Pi Zero/1 and up, as notevault's arm1176 target
  mkdir -p "$work/$p"
  ldflags="-s -w -buildid= -X main.version=$version"
  [ $goos = windows ] && ldflags="$ldflags -H=windowsgui"
  env "${env[@]}" go build -trimpath -buildvcs=false -ldflags "$ldflags" -o "$work/$p/$exe" ./cmd/persona
  members=("$exe" RELEASES.md)
  chmod 0755 "$work/$p/$exe"
  cp RELEASES.md "$work/$p/RELEASES.md" # the release notes, also built into the app's About
  chmod 0644 "$work/$p/RELEASES.md"
  if [ $goos != windows ]; then
    cp build/icon.png "$work/$p/icon.png"
    chmod 0644 "$work/$p/icon.png"
    members+=(icon.png)
  fi
  touch -d "@$SOURCE_DATE_EPOCH" "${members[@]/#/$work/$p/}"
  name=$product-$p.tar.gz
  tar -C "$work/$p" --sort=name --owner=0 --group=0 --numeric-owner \
      --mtime="@$SOURCE_DATE_EPOCH" --format=gnu -cf - "${members[@]}" | gzip -n -9 > "$out/$name"
  files+=("$p" "$name")
  echo "built $p" >&2
done

{
  printf '{\n  "product": "%s",\n  "version": "%s",\n  "commit": "%s",\n  "bin": "%s",\n  "files": [\n' \
    "$product" "$version" "$commit" "$bin"
  for ((i = 0; i < ${#files[@]}; i += 2)); do
    sep=,; [ $((i + 2)) = ${#files[@]} ] && sep=
    printf '    {"platform": "%s", "name": "%s"}%s\n' "${files[i]}" "${files[i+1]}" "$sep"
  done
  printf '  ],\n'
  printf '  "summary": "Your own keypair identity: sign, publish and verify Nostr events and attestations, with the key encrypted on your device. Watches for anyone else revoking your key.",\n'
  # source (hearth D006): anyone can clone the public repository at
  # `commit` and rerun this script to rebuild the same archives, which
  # `hearth verify-build persona` does. creator comes once persona's
  # releases are signed with a creator (or a delegated build) key.
  printf '  "source": {"repo": "https://github.com/lnd3/persona", "command": "build/build.sh"},\n'
  printf '  "desktop": {"name": "persona", "publisher": "cinderapps", "shortcut": true, "login": "ask", "restart": "quit-command", "quit": ["quit"], "login_args": ["--tray"], "icon": "icon.png"}\n'
  printf '}\n'
} > "$out/release.json"
echo "wrote $out/release.json ($version)" >&2
