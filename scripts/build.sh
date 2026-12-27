#!/usr/bin/env bash
# Build against the official GoModel source and its prebuilt dashboard.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
upstream=$(realpath "${1:?Usage: scripts/build.sh /path/to/gomodel-source [output-binary]}")
output=$(realpath -m "${2:-$root/dist/gomodel-arch-router}")
version=0.2.15
commit=6441ef50253ddacc3421f3cf5f64721a2f6bbcf8
go_version=1.27.5
model_revision=c3a3b356644a64c519091e56d1a19d013eb5290e

if [[ $(go env GOVERSION) != "go$go_version" ]]; then
    echo "Go $go_version is required" >&2
    exit 1
fi
if ! grep -Fxq 'module github.com/enterpilot/gomodel' "$upstream/go.mod" ||
   ! grep -Fxq "go $go_version" "$upstream/go.mod"; then
    echo "Expected the GoModel v$version source tree" >&2
    exit 1
fi
if [[ -e "$upstream/.git" ]] && [[ $(git -C "$upstream" rev-parse HEAD) != "$commit" ]]; then
    echo "Expected upstream commit $commit" >&2
    exit 1
fi
test -f "$upstream/internal/admin/dashboard/static/dist/index.html"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/project"
cp -R "$root/go.mod" "$root/internal" "$root/cmd" "$work/project/"

# Fetch the official prompt at build time only, not at gateway startup or
# inference time. The checkout itself remains independent of the model card.
curl --fail --silent --show-error --location --retry 3 --max-time 60 \
    "https://huggingface.co/katanemo/Arch-Router-1.5B/resolve/$model_revision/README.md" \
    -o "$work/project/cmd/gomodel-arch-router/arch-router-readme.md"

export GOTOOLCHAIN=local
export CGO_ENABLED=0
# Keep compilation within the resources of a small LXC.
export GOMAXPROCS=${GOMAXPROCS:-2}

cd "$work"
GOWORK=off go work init "$work/project" "$upstream"
export GOWORK="$work/go.work"
cd "$work/project"

go test -p 1 ./...
go vet -p 1 ./...

mkdir -p "$(dirname "$output")"
built_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
go build -p 1 -trimpath -tags grpcnotrace \
    -ldflags "-s -w -X github.com/enterpilot/gomodel/internal/version.Version=$version -X github.com/enterpilot/gomodel/internal/version.Commit=$commit -X github.com/enterpilot/gomodel/internal/version.Date=$built_at" \
    -o "$work/gomodel-arch-router" ./cmd/gomodel-arch-router
install -m 0755 "$work/gomodel-arch-router" "$output"
"$output" --version
