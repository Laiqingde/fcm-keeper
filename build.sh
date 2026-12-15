#!/bin/bash
# 一键构建：测试并交叉编译守护程序 → 放进 App 的 assets → 构建 App。产物在 dist/。
# 需要：Go 1.26+（golang.org/x/sys v0.49.0 的要求）、JDK 17、Android SDK（app/local.properties 里的 sdk.dir）。
set -euo pipefail
cd "$(dirname "$0")"
VER=$(grep '^const version' daemon/main.go | cut -d'"' -f2)

(cd daemon && go test ./... && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 \
  go build -buildvcs=false -trimpath -ldflags "-s -w" -o ../dist/fcm-keeper-arm64 .)
ASSETS=app/app/src/main/assets
mkdir -p $ASSETS
cp dist/fcm-keeper-arm64 $ASSETS/fcm-keeper
cp scripts/start.sh scripts/stop.sh $ASSETS/

(cd app && ./gradlew -q assembleRelease)
APPVER=$(grep 'versionName' app/app/build.gradle.kts | cut -d'"' -f2)
cp app/app/build/outputs/apk/release/app-release.apk dist/FCM-Monitor-v$APPVER.apk
echo "守护程序 v${VER}，App v${APPVER} → dist/"
ls -l dist/
