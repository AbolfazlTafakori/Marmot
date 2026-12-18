# Run from the repository root with the cached Linux Go image and modules.
$ErrorActionPreference='Stop'
docker run --pull=never --rm --network none --device /dev/net/tun --cap-add NET_ADMIN -v "${PWD}/scripts:/scripts:ro" --ulimit nofile=131072:131072 --memory=7g --cpus=6 -v "${PWD}/backend:/src:ro" -w /src -v marmot-gomod:/go/pkg/mod -v marmot-gobuild-cache:/root/.cache/go-build -e GOTOOLCHAIN=local golang:1.27 sh -ec 'echo "{\"Replace\":{\"/src/internal/node/tun_pair_linux_test.go\":\"/scripts/tun_pair_linux_test.go.txt\"}}" > /tmp/overlay.json;go test -overlay=/tmp/overlay.json -race -v -count=3 -run ^TestRealTUNOverMarmot$ ./internal/node'
if ($LASTEXITCODE) {throw 'real TUN overlay test failed'}
