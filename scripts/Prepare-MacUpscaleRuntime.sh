#!/bin/sh
set -eu

stage=$1
version=1.24.4
digest=93787795f47e1eee369182e43ed51b9e5da0878ab0346aecf4258979b8bba989
asset="onnxruntime-osx-arm64-$version"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
archive=${2:-"$work/$asset.tgz"}
if [ "$#" -eq 1 ]; then
    curl --fail --silent --show-error --location --retry 3 --output "$archive" \
        "https://github.com/microsoft/onnxruntime/releases/download/v$version/$asset.tgz"
fi
actual=$(shasum -a 256 "$archive")
if [ "${actual%% *}" != "$digest" ]; then
    printf '%s\n' 'ONNX Runtime archive SHA-256 mismatch' >&2
    exit 1
fi
tar -xzf "$archive" -C "$work" \
    "$asset/lib/libonnxruntime.$version.dylib" "$asset/LICENSE" "$asset/ThirdPartyNotices.txt" "$asset/Privacy.md"
cp "$work/$asset/lib/libonnxruntime.$version.dylib" "$stage/"
cp "$work/$asset/LICENSE" "$stage/LICENSE-onnxruntime.txt"
cp "$work/$asset/ThirdPartyNotices.txt" "$stage/ThirdPartyNotices-onnxruntime.txt"
cp "$work/$asset/Privacy.md" "$stage/Privacy-onnxruntime.md"
