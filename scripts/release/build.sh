#!/usr/bin/env bash
set -euo pipefail

fail() {
    printf 'release: %s\n' "$*" >&2
    exit 1
}

require_file() {
    [[ -f $1 && -s $1 ]] || fail "$1 is missing or empty"
}

usage() {
    fail "usage: $0 [commit] | $0 --packages DIR [commit] | $0 --archives DIR"
}

mode=all
staged=
case ${1:-} in
--packages | --archives)
    [[ $# -ge 2 ]] || usage
    mode=${1#--}
    staged=$2
    shift 2
    ;;
-*) usage ;;
esac
[[ $# -le 1 && ($mode != archives || $# -eq 0) ]] || usage

platforms=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)
stamps=archive-stamps

root=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
output="$root/dist"
if [[ $mode == packages ]]; then
    [[ ! -e $staged && ! -L $staged ]] || fail "move or remove $staged before building"
else
    [[ ! -e $output && ! -L $output ]] || fail "move or remove $output before building"
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/pathshape-release.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

export CGO_ENABLED=0 GOWORK=off GOFLAGS=
host="$(go env GOHOSTOS)/$(go env GOHOSTARCH)"

if [[ $mode != archives ]]; then
revision=$(git -C "$root" rev-parse --verify --end-of-options "${1:-HEAD}^{commit}")
git clone --no-local --no-checkout -- "$root" "$work/source"
cd "$work/source"
if ! git cat-file -e "$revision^{commit}"; then
    git fetch --no-tags origin "$revision"
fi
git checkout --detach "$revision"

documents=(LICENSE NOTICE README.md THIRD_PARTY_NOTICES)
for document in "${documents[@]}"; do
    require_file "$document"
done

version=${RELEASE_VERSION:-$(git describe --tags --match 'v*' --exact-match HEAD 2>/dev/null || echo 0.3.0-dev)}
commit=$(git rev-parse --short HEAD)
date=$(git log -1 --format=%cI)
archive_epoch=$(git log -1 --format=%ct)
archive_touch_time=$(TZ=UTC git -c log.date=format-local:%Y%m%d%H%M.%S log -1 --format=%cd)
ldflags="-s -w -X main.version=$version -X main.commit=$commit -X main.buildDate=$date"

mkdir "$work/package"
for platform in "${platforms[@]}"; do
    os=${platform%/*}
    arch=${platform#*/}
    executable=pathshape
    if [[ $os == windows ]]; then
        executable=pathshape.exe
    fi

    printf 'Building %s\n' "$platform" >&2
    name="${os}_${arch}"
    package="$work/package/$name"
    mkdir "$package"
    binary="$package/$executable"
    GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$ldflags" -o "$binary" ./cmd/pathshape

    if [[ $platform == "$host" ]]; then
        actual=$("$binary" --version)
        case "$actual" in
            *"pathshape $version (commit $commit, built $date,"*) ;;
            *) fail "unexpected version stamps in $platform: $actual" ;;
        esac
    fi

    cp -- "${documents[@]}" "$package/"
done

printf '%s\n' "$archive_epoch" "$archive_touch_time" "${documents[@]}" > "$work/package/$stamps"
cd "$root"
if [[ $mode == packages ]]; then
    mv -- "$work/package" "$staged"
    printf '%s\n' "$staged"
    exit 0
fi
staged="$work/package"
fi

require_file "$staged/$stamps"
mapfile -t documents < "$staged/$stamps"
[[ ${#documents[@]} -ge 4 ]] || fail "$staged/$stamps: names no documents"
archive_epoch=${documents[0]}
archive_touch_time=${documents[1]}
documents=("${documents[@]:2}")
[[ $archive_epoch =~ ^[0-9]+$ && $archive_touch_time =~ ^[0-9]{12}\.[0-9]{2}$ ]] || fail "$staged/$stamps: unexpected times"
for document in "${documents[@]}"; do
    [[ $document =~ ^[A-Za-z][A-Za-z0-9_.]*$ ]] || fail "$staged/$stamps: unexpected document name"
done
names=()
executables=()
for platform in "${platforms[@]}"; do
    name="${platform%/*}_${platform#*/}"
    executable=pathshape
    if [[ $platform == windows/* ]]; then
        executable=pathshape.exe
    fi
    for member in "$executable" "${documents[@]}"; do
        [[ ! -L $staged/$name/$member ]] || fail "$staged/$name/$member is a link"
        require_file "$staged/$name/$member"
    done
    found=$(find "$staged/$name" -mindepth 1 | wc -l)
    [[ $found -eq $((${#documents[@]} + 1)) ]] || fail "$staged/$name holds other files than the package's"
    chmod 644 "$staged/$name"/*
    chmod 755 "$staged/$name/$executable"
    names+=("$name")
    executables+=("$executable")
done
mkdir "$work/archives"

cat > "$work/zip.go" <<'GO'
package main

import (
	"archive/zip"
	"log"
	"os"
)

func main() {
	archive, err := os.Create(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	writer := zip.NewWriter(archive)
	if err := writer.AddFS(os.DirFS(os.Args[2])); err != nil {
		log.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		log.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		log.Fatal(err)
	}
}
GO

archives=()
for index in "${!names[@]}"; do
    package="$staged/${names[index]}"
    members=("${executables[index]}" "${documents[@]}")
    if [[ ${names[index]} == windows_* ]]; then
        archive="pathshape_${names[index]}.zip"
        (cd "$package" && TZ=UTC touch -t "$archive_touch_time" "${members[@]}")
        GOOS="${host%/*}" GOARCH="${host#*/}" go run "$work/zip.go" "$work/archives/$archive" "$package"
    else
        archive="pathshape_${names[index]}.tar.gz"
        printf '%s\n' "${members[@]}" | LC_ALL=C sort |
            tar --owner=0 --group=0 --numeric-owner --mtime="@$archive_epoch" --sort=name \
                -cf - -C "$package" -T - |
            gzip -n -9 > "$work/archives/$archive"
    fi
    archives+=("$archive")
done

(
    cd "$work/archives"
    if command -v sha256sum >/dev/null; then
        sha256sum "${archives[@]}" > SHA256SUMS
    else
        shasum -a 256 "${archives[@]}" > SHA256SUMS
    fi
)

mkdir -- "$output"
mv -- "$work/archives/"* "$output/"
printf '%s\n' "$output"
