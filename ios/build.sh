#!/bin/sh
# Builds what the Xcode project needs, on a Mac: sh ios/build.sh [iphoneos] [iphonesimulator]
# It needs Xcode, Go and Node. Afterwards ios/Vholta.xcodeproj builds the app.
set -eu
cd "$(dirname "$0")/.."
work=build/ios
mkdir -p "$work"
[ $# -gt 0 ] || set -- iphoneos iphonesimulator

# Tor comes built by the iCepa project (Onion Browser, Orbot). The sum is the one of its release.
tor=409.18.1
sum=366fcc5b32979c160811b3580b30b209b39c434d259606d07d23c2a49949696a
zip=$work/tor-$tor.zip
[ -f "$zip" ] || curl -fsSL --retry 3 -o "$zip" "https://github.com/iCepa/Tor.framework/releases/download/$tor/tor-nolzma.xcframework.zip"
echo "$sum  $zip" | shasum -a 256 -c - >/dev/null || { echo "This is not the Tor we know: $zip" >&2; exit 1; }

(cd ui && npm ci --no-audit --no-fund --silent && npm run build --silent) &
ui=$!

for sdk in "$@"; do
	case $sdk in
	iphoneos) slice=ios-arm64 target=arm64-apple-ios17.0 ;;
	iphonesimulator) slice=ios-arm64_x86_64-simulator target=arm64-apple-ios17.0-simulator ;;
	*) echo "unknown $sdk" >&2; exit 1 ;;
	esac
	to=$work/$sdk
	mkdir -p "$to"
	unzip -p "$zip" "tor-nolzma.xcframework/$slice/tor-nolzma.a" > "$to/fat.a"
	if lipo -info "$to/fat.a" | grep -q Non-fat; then mv "$to/fat.a" "$to/libtor.a"; else lipo "$to/fat.a" -thin arm64 -output "$to/libtor.a"; rm "$to/fat.a"; fi
	flags="-isysroot $(xcrun --sdk "$sdk" --show-sdk-path) -target $target"
	GOOS=ios GOARCH=arm64 CGO_ENABLED=1 CC="$(xcrun --sdk "$sdk" --find clang)" CGO_CFLAGS="$flags -O2" CGO_LDFLAGS="$flags" \
		go build -modfile=go.ios.mod -buildmode=c-archive -trimpath -ldflags '-s -w -buildid=' -o "$to/libvholta.a" .
	rm -f "$to/libvholta.h"
done
wait $ui
node ios/licences.mjs ios/Licences.txt
