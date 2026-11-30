# 构建 Go 组网核心：Android AAR（gomobile）+ Windows 桌面 c-shared DLL
# 产物：
#   android/app/libs/noap2p.aar
#   noa_p2p.dll（放到 Windows release 目录）
$ErrorActionPreference = "Stop"

# 播放器仓库自带的 Go 核心源码（GitHub 开源构建无需访问任何私仓）
$project = Split-Path -Parent $PSScriptRoot
$backend = $project
$env:GOWORK = "off"

go install golang.org/x/mobile/cmd/gomobile@latest
go install golang.org/x/mobile/cmd/gobind@latest
$env:PATH += ";$((go env GOPATH))\bin"
gomobile init

Push-Location $backend
try {
    New-Item -ItemType Directory -Force -Path "$project\android\app\libs" | Out-Null
    # Go 1.23+ 的 linkname 限制 + wlynxg/anet，需要 -checklinkname=0；Android 15 要求 16KB 页对齐
    $env:CGO_LDFLAGS = "-O2 -s -w -Wl,-z,max-page-size=16384"
    gomobile bind '-target=android' '-androidapi=24' '-javapkg=site.luckykeeper.noap2p' '-ldflags=-checklinkname=0 -s -w' "-o=$project\android\app\libs\noap2p.aar" ./p2p/mobile

    $env:CGO_ENABLED = "1"
    # Go 1.25+ + TDM-GCC(binutils 2.36) 的 DWARF5 会生成 Windows 拒绝加载的 PE，需剥离调试符号
    go build -buildmode=c-shared -ldflags="-s -w -checklinkname=0" -o "$project\noa_p2p.dll" ./p2p/desktop
    Write-Host "已生成 $project\android\app\libs\noap2p.aar 与 $project\noa_p2p.dll"
} finally {
    Pop-Location
}
