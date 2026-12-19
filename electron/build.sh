#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

# Build on the same OS/architecture as the Electron package (no cross-builds).
backend=new-api
ldflags='-s -w'
case "$(uname -s)" in
    Darwin) platform=mac ;;
    Linux) platform=linux; ldflags+=' -linkmode external -extldflags=-static' ;;
    MINGW*|MSYS*|CYGWIN*) platform=win; backend+=.exe; ldflags+=' -linkmode external -extldflags=-static' ;;
    *) echo 'Unsupported Electron platform' >&2; exit 1 ;;
esac

version=$(tr -d '[:space:]' < VERSION)
export VITE_REACT_APP_VERSION="$version"
(cd web && bun install --frozen-lockfile)
(cd web/default && DISABLE_ESLINT_PLUGIN=true bun run build)
(cd web/classic && bun run build)

bash bin/build-native.sh
CGO_ENABLED=1 go build -ldflags "$ldflags -X github.com/QuantumNous/new-api/common.Version=$version" -o "$backend" .

cd electron
npm ci
npm run "build:$platform" -- --publish never --config.extraMetadata.version="${version#v}"
