#!/bin/sh
# Assembles the mini.getfusi.com site into one directory. The catalog, OAuth
# client metadata, install script, images and font are copied from where the
# binary and the README use them, so the site never holds a second copy.
set -eu

out=${1:?usage: site/build.sh OUT_DIR}
root=$(cd "$(dirname "$0")/.." && pwd)

rm -rf "$out"
mkdir -p "$out/catalog" "$out/oauth" "$out/images" "$out/fonts"
out=$(cd "$out" && pwd)

cp "$root/site/index.html" "$root/site/style.css" "$root/site/docs.css" "$root"/site/*.webp "$root"/site/*.png "$root/site/favicon.ico" "$out/"
cp "$root/install.sh" "$out/install.sh"
cp "$root/catalog/v1.json" "$out/catalog/v1.json"
cp "$root/oauth/client-metadata.json" "$out/oauth/client-metadata.json"
cp "$root"/docs/images/call-flow-*.svg "$out/images/"
cp "$root/internal/webtheme/archivo.woff2" "$root/internal/webtheme/ARCHIVO-OFL.txt" "$out/fonts/"

# The public docs, rendered to plain HTML. docs/internal/ stays on GitHub only. docsgen also
# embeds the header mark, internal/webtheme/mini-mark.webp, in every page, the home page included.
(cd "$root/site/docsgen" && go run . "$root/docs" "$out")
