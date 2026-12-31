#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

mkdir -p dist/pages
sed 's/<body data-mode="local">/<body data-mode="demo">/' web/index.html > dist/pages/index.html
grep -q '<body data-mode="demo">' dist/pages/index.html
cp web/app.js web/styles.css demo/scenarios.json dist/pages/
