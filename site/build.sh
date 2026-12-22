#!/bin/sh
# Assembles the mini.getfusi.com site into one directory. The catalog, OAuth
# client metadata, install script, configure-server skill, images and font are
# copied from where the binary and the README use them, so the site never holds
# a second copy.
set -eu

out=${1:?usage: site/build.sh OUT_DIR}
root=$(cd "$(dirname "$0")/.." && pwd)

rm -rf "$out"
mkdir -p "$out/catalog" "$out/oauth" "$out/images" "$out/fonts"
out=$(cd "$out" && pwd)

cp "$root/site/style.css" "$root/site/docs.css" "$root"/site/*.webp "$root"/site/*.png "$root/site/favicon.ico" "$out/"
cp "$root/install.sh" "$out/install.sh"
cp "$root/catalog/v1.json" "$out/catalog/v1.json"
cp "$root/oauth/client-metadata.json" "$out/oauth/client-metadata.json"
cp -R "$root/docs/images/." "$out/images/"
cp "$root/internal/webtheme/archivo.woff2" "$root/internal/webtheme/ARCHIVO-OFL.txt" "$out/fonts/"

(cd "$root/site/docsgen" && go run . "$root/docs" "$out")
cp "$root/internal/skills/configure-server/SKILL.md" "$out/docs/configure-server.md"
