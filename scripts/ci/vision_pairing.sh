#!/bin/bash

publish_pairing_frames() {
  local source_dir="$1" dest_dir="$2" phase
  mkdir -p "$dest_dir"
  for phase in pairing paired restart-reconnected cold-reconnected; do
    [ -s "$source_dir/$phase.png" ] || { echo "Missing pairing framebuffer: $phase" >&2; return 1; }
    cp "$source_dir/$phase.png" "$dest_dir/$phase.png" || return 1
  done
}

vision_pairing_case() (
  set -euo pipefail
  appearance="$1" mock_pid='' capture_pid='' device_id='' address=''
  evidence="$OUTPUT/pairing-$appearance"
  mkdir "$evidence"
  started=$(date +%s)
  pairing_name="$SIM_NAME Pairing $appearance"
  release_case() {
    local status=$?
    trap - EXIT
    set +e
    if [ -n "$capture_pid" ]; then
      kill "$capture_pid" 2>/dev/null || true
      wait "$capture_pid" || true
    fi
    if [ -n "$mock_pid" ]; then
      kill "$mock_pid" 2>/dev/null || true
      wait "$mock_pid" || true
    fi
    if [ "$status" -ne 0 ]; then
      python3 "$CI_ROOT/scripts/ci/vision_pairing_failure.py" "$evidence" "$DIAGNOSTICS/pairing-failure/$appearance" \
        "$device_id" "$started" "$status" || echo "Pairing diagnostic collection incomplete" >&2
    fi
    cleanup_device "$device_id" "$pairing_name" 1
    exit "$status"
  }
  trap release_case EXIT
  ci_run "Create $appearance pairing simulator" 120 xcrun simctl create "$pairing_name" "$vision_device" "$vision_runtime" > "$evidence/device.log"
  device_id=$(simulator_udid "$evidence/device.log")
  ci_run 'Boot pairing simulator' 120 xcrun simctl boot "$device_id"
  ci_run 'Wait for pairing simulator' 600 xcrun simctl bootstatus "$device_id" -b
  python3 "$CI_ROOT/scripts/ci/vision_pairing_capture.py" "$device_id" "$evidence" > "$evidence/capture.log" 2>&1 &
  capture_pid=$!
  local pair_code="jp_vision_pairing_$appearance"
  : > "$evidence/hub.log"
  PORT=0 MOCK_PAIR_TOKEN="$pair_code" MOCK_PAIR_GRACE=2 MOCK_RESTART=1 python3 -B -u "$SOURCE/scripts/mock/mock_hub.py" > "$evidence/hub.log" 2>&1 &
  mock_pid=$!
  for ((attempt=0; attempt<120; attempt++)); do
    kill -0 "$mock_pid" || return 1
    address=$(sed -nE 's/^mock hub on (127\.0\.0\.1:[0-9]+)$/http:\/\/\1/p' "$evidence/hub.log")
    kill -0 "$capture_pid" || return 1
    if [ -n "$address" ] && [ -s "$evidence/capture-port" ]; then break; fi
    sleep 0.5
  done
  [ -n "$address" ] || { echo 'pairing fixture did not publish its address' >&2; return 1; }
  TEST_RUNNER_PERSONA_CAPTURE_PORT="$(cat "$evidence/capture-port")" \
    TEST_RUNNER_PERSONA_MOCK_HUB="$address" TEST_RUNNER_PERSONA_PAIR_CODE="$pair_code" \
    ci_run "Test $appearance pairing and reconnection" 1200 "${pairing_xcode[@]}" \
      -destination "id=$device_id" -parallel-testing-enabled NO \
      "-only-testing:PersonaVisionUITests/PairingReconnectTests/test${appearance}PairAndReconnect" \
      -resultBundlePath "$evidence/tests.xcresult" test-without-building
  ci_run 'Verify pairing test executed' 120 python3 "$CI_ROOT/scripts/ci/apple_result.py" \
    "$evidence/tests.xcresult" PairingReconnectTests
  ci_run 'Export pairing screenshots' 120 xcrun xcresulttool export attachments \
    --path "$evidence/tests.xcresult" --output-path "$evidence/attachments"
  publish_pairing_frames "$evidence" "$DIAGNOSTICS/pairing/$appearance"
)

vision_pairing() {
  local pairing_xcode=("${XCODE[@]}" -scheme PersonaVision -derivedDataPath "$OUTPUT/vision"
    -disableAutomaticPackageResolution "${TEST_SIGNING[@]}")
  ci_run 'Build Vision Pro pairing tests' 1200 "${pairing_xcode[@]}" \
    -destination 'generic/platform=visionOS Simulator' ARCHS="$(uname -m)" ONLY_ACTIVE_ARCH=YES build-for-testing
  vision_pairing_case Light
  vision_pairing_case Dark
}
