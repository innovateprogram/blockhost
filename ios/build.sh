#!/bin/bash
set -euo pipefail

kind="${1:-device}"
here="$(cd "$(dirname "$0")" && pwd)"
root="$(dirname "$here")"
out="$root/dist/ios"
min=16.0

case "$kind" in
  device) target=aarch64-apple-ios sdk=iphoneos platform=iPhoneOS ;;
  simulator) target=aarch64-apple-ios-sim sdk=iphonesimulator platform=iPhoneSimulator ;;
  *) echo "usage: $0 [device|simulator]" >&2; exit 2 ;;
esac

export IPHONEOS_DEPLOYMENT_TARGET="$min"
version="$(sed -n 's/^version = "\(.*\)"/\1/p' "$root/app/Cargo.toml" | head -1)"
build="${BUILD_NUMBER:-1}"

(cd "$root/app" && cargo build --release --locked --target "$target")

app="$out/$kind/Payload/BlockHost.app"
rm -rf "$out/$kind"
mkdir -p "$app"
cp "$root/app/target/$target/release/blockhost-ui" "$app/BlockHost"
cp "$here/Info.plist" "$app/Info.plist"
printf 'APPL????' > "$app/PkgInfo"

xcrun actool "$here/Assets.xcassets" --compile "$app" --platform "$sdk" --minimum-deployment-target "$min" \
  --app-icon AppIcon --target-device iphone --output-partial-info-plist "$out/$kind/icons.plist" \
  --output-format human-readable-text --errors --warnings

plist=/usr/libexec/PlistBuddy
"$plist" -c "Merge $out/$kind/icons.plist" "$app/Info.plist"
"$plist" -c "Set :CFBundleShortVersionString ${version%%-*}" "$app/Info.plist"
"$plist" -c "Set :CFBundleVersion $build" "$app/Info.plist"
"$plist" -c "Add :CFBundleSupportedPlatforms array" -c "Add :CFBundleSupportedPlatforms:0 string $platform" "$app/Info.plist"
"$plist" -c "Add :DTPlatformName string $sdk" "$app/Info.plist"
"$plist" -c "Add :DTSDKName string $sdk$(xcrun --sdk "$sdk" --show-sdk-version)" "$app/Info.plist"
"$plist" -c "Add :DTPlatformVersion string $(xcrun --sdk "$sdk" --show-sdk-platform-version)" "$app/Info.plist"
xcode="$(xcodebuild -version | awk '/^Xcode/ {split($2, v, "."); printf "%02d%d%d", v[1], v[2], v[3]}')"
"$plist" -c "Add :DTXcode string $xcode" "$app/Info.plist"
plutil -convert binary1 "$app/Info.plist"
plutil -lint "$app/Info.plist"

rm "$out/$kind/icons.plist"
if [ "$kind" = device ]; then
  (cd "$out/$kind" && zip -qry ../BlockHost.ipa Payload)
  ls -lh "$out/BlockHost.ipa"
fi
