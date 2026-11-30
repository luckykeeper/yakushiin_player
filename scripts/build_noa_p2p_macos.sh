#!/usr/bin/env bash
set -euo pipefail

PROJECT="$(cd "$(dirname "$0")/.." && pwd)"
# 播放器仓库自带的 Go 核心源码（GitHub 开源构建无需访问任何私仓）
BACKEND="$PROJECT"
export GOWORK=off

go install golang.org/x/mobile/cmd/gomobile@latest
go install golang.org/x/mobile/cmd/gobind@latest
export PATH="$PATH:$(go env GOPATH)/bin"
gomobile init

cd "$BACKEND"
mkdir -p "$PROJECT/ios/Runner/Frameworks"
gomobile bind -target=ios -prefix=NoaP2P -ldflags="-checklinkname=0 -s -w" -o "$PROJECT/ios/Runner/Frameworks/NoaP2P.xcframework" ./p2p/mobile

CGO_ENABLED=1 go build -buildmode=c-shared -ldflags="-s -w -checklinkname=0" -o "$PROJECT/libnoa_p2p.dylib" ./p2p/desktop
echo "Generated NoaP2P.xcframework and libnoa_p2p.dylib"
