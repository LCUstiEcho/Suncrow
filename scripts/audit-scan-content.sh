#!/usr/bin/env bash
# Run the release gates for bundled fingerprint and wordlist quality.
set -euo pipefail
cd "$(dirname "$0")/.."

echo "==> fingerprint pack quality"
go test -count=1 -v ./db -run '^TestBundledFingerprintPack(SyntheticRecall|CuratedSamples|BenignSamples|QualityGate)$'

echo "==> wordlist quality"
go test -count=1 -v ./scan -run '^TestBuiltin(ContentCatalogIsConsistent|WordlistsAreScannerReady|WordlistQualityGate)$'

