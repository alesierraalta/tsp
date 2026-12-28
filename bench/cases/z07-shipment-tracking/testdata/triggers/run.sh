#!/bin/sh
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -R "$1"/. "$tmp"/
mkdir "$tmp/zzprobe"
cp testdata/triggers/main.go "$tmp/zzprobe/main.go"
cd "$tmp"
go run ./zzprobe "$2"
