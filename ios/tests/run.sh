#!/bin/bash
set -uo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
app="$root/dist/ios/simulator/Payload/BlockHost.app"
shots="$root/dist/ios/screens"
work="$(mktemp -d)"
bundle=io.github.innovateprogram.blockhost
mkdir -p "$shots" "$work/data" "$work/home"

"$here/macos-daemon.sh" "$work/blockhostd" || exit 1
(cd "$work/home" && HOME="$work/home" "$work/blockhostd" -listen 127.0.0.1:8080 -tls-listen 127.0.0.1:8443 -data "$work/data" > "$shots/daemon.log" 2>&1) &
daemon=$!
trap 'kill $daemon 2>/dev/null' EXIT
for _ in $(seq 30); do curl -sf http://127.0.0.1:8080/api/discover > /dev/null && break; sleep 1; done

password="test-$(uuidgen)"
post() { curl -s -A "BlockHost app" -H "Content-Type: application/json" "$@"; }
post -d "{\"password\":\"$password\",\"hostname\":\"testserver\",\"timezone\":\"UTC\",\"code\":\"\"}" http://127.0.0.1:8080/api/setup > /dev/null
pair="$(post -d "{\"password\":\"$password\",\"name\":\"Simulator\"}" http://127.0.0.1:8080/api/auth/pair)"
token="$(printf '%s' "$pair" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')"
auth="Authorization: Bearer $token"
server="$(post -H "$auth" -d '{"name":"Survival","type":"vanilla","version":"1.21.8","ramMB":1024,"port":25565,"eula":true}' http://127.0.0.1:8080/api/servers | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
echo "test file" > "$work/data/servers/$server/aaa.txt"
python3 "$here/fake-ntfy.py" 9099 "$shots/alerts-received.log" &
ntfy=$!
trap 'kill $daemon $ntfy 2>/dev/null' EXIT
post -X PUT -H "$auth" -d '{"server":"http://127.0.0.1:9099"}' http://127.0.0.1:8080/api/system/notify
print="$(openssl s_client -connect 127.0.0.1:8443 < /dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256 | sed 's/.*=//')"
short="$(printf '%s' "$print" | tr -d ':' | tr 'A-F' 'a-f' | cut -c1-16)"

device="$(xcrun simctl list devices available -j | python3 -c '
import json, sys
found = [d for k, v in sorted(json.load(sys.stdin)["devices"].items()) if "iOS" in k for d in v if d["name"].startswith("iPhone")]
pro = [d for d in found if d["name"].endswith("Pro")] or found
print(pro[-1]["udid"])')"
xcrun simctl list devices | grep "$device"
xcrun simctl boot "$device"
xcrun simctl bootstatus "$device" -b > /dev/null
xcrun simctl ui "$device" appearance dark
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false
xcrun simctl install "$device" "$app" || exit 1

pid="$(xcrun simctl launch --stdout="$shots/first-launch.out" --stderr="$shots/first-launch.log" "$device" "$bundle" | sed 's/.*: //')"
echo "first launch: process $pid"
sleep 8
if [ -z "$pid" ] || ! kill -0 "$pid"; then
  echo "error: the app closed right after opening"
  cat "$shots/first-launch.log"
  exit 1
fi
xcrun simctl io "$device" screenshot "$shots/00-first-launch.png"
xcrun simctl terminate "$device" "$bundle"

cd "$here"
xcodegen generate --quiet || exit 1
xcodebuild build-for-testing -quiet -project BlockHostTests.xcodeproj -scheme ScreenTests -destination "id=$device" -derivedDataPath "$work/dd" || exit 1

status=0
run() {
  TEST_RUNNER_SHOTS="$shots" TEST_RUNNER_HOST="$short" TEST_RUNNER_SERVER="$server" \
    xcodebuild test-without-building -project BlockHostTests.xcodeproj -scheme ScreenTests -destination "id=$device" -derivedDataPath "$work/dd" \
    "$@" > "$work/test.log" 2>&1 || status=1
  grep -E "error:|Test Case.*(passed|failed)" "$work/test.log"
}

run -only-testing:ScreenTests/ScreenTests/test1Connect

data="$(xcrun simctl get_app_container "$device" "$bundle" data)/Library/Application Support/BlockHost"
xcrun simctl terminate "$device" "$bundle" 2>/dev/null
mkdir -p "$data"
cat > "$data/servers.json" <<JSON
{"servers":[{"id":"127.0.0.1:8443","name":"testserver","address":"127.0.0.1:8443","fingerprint":"$print","token":"$token"}],"last":"127.0.0.1:8443","theme":""}
JSON
run -only-testing:ScreenTests/ScreenTests/test2Screens -only-testing:ScreenTests/ScreenTests/test3Light -only-testing:ScreenTests/ScreenTests/test4Link \
  -only-testing:ScreenTests/ScreenTests/test5Files -only-testing:ScreenTests/ScreenTests/test6Alerts

if [ -e "$work/home/proof" ]; then
  echo "touch, keyboard, TLS and terminal work in the simulator"
else
  echo "error: the terminal command typed in the app never reached the server"
  status=1
fi
if grep -q '"topic"' "$shots/alerts-received.log"; then
  echo "an alert sent from the app reached the fake ntfy server"
else
  echo "error: the test alert never arrived"
  status=1
fi
find ~/Library/Logs/DiagnosticReports -name 'BlockHost*' -newer "$work/data" -exec cp {} "$shots/" \; 2>/dev/null
xcrun simctl spawn "$device" log show --last 5m --predicate 'process == "BlockHost"' --style compact 2>/dev/null | tail -300 > "$shots/app.log"
ls "$shots"
exit $status
