#!/bin/sh
# usage: sh testdata/triggers/run.sh <project-dir> <D1|D2|D3>
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -R "$1"/. "$tmp"/
mkdir "$tmp/zzprobe"
cp "$here/probe.go.txt" "$tmp/zzprobe/main.go"
cd "$tmp"
go run ./zzprobe "$2"
