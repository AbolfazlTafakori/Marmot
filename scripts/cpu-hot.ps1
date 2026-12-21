param([switch]$Traffic)
# Exercise the real status handler's scheduler metric in one running Go process.
$ErrorActionPreference='Stop'
$name='marmot-cpu-'+[guid]::NewGuid().ToString('N')
function Wait-MarmotCPU([int]$count) {
    $deadline=(Get-Date).AddSeconds(120)
    do {
        $log=docker logs $name 2>&1
        if (($log | Select-Object -Last 1) -match "procs=$count$") {return}
        if ((docker inspect -f '{{.State.Running}}' $name) -ne 'true') {throw "$log"}
        Start-Sleep -Seconds 1
    } while ((Get-Date) -lt $deadline)
    throw "scheduler did not reach $count. $log"
}
try {
    $package='api'
    $source='cpu_hot_linux_test.go.txt'
    if ($Traffic) {
        $package='session'
        $source='cpu_data_linux_test.go.txt'
    }
    docker run --pull=never -d --name $name --network none --memory=1g --memory-swap=2g --cpuset-cpus=0-1 -v "${PWD}/scripts:/scripts:ro" -v "${PWD}/backend:/src:ro" -w /src -v marmot-gomod:/go/pkg/mod -v marmot-gobuild-cache:/root/.cache/go-build -e PKG=$package -e SOURCE=$source -e GOTOOLCHAIN=local golang:1.27 sh -ec 'echo "{\"Replace\":{\"/src/internal/${PKG}/hot_linux_test.go\":\"/scripts/${SOURCE}\"}}" > /tmp/overlay.json;go test -overlay=/tmp/overlay.json -v -count=1 -run ^TestLiveCPUSizing$ ./internal/${PKG}'
    if ($LASTEXITCODE) {throw 'cannot start CPU test'}
    Wait-MarmotCPU 2
    docker update --memory=1536m --cpuset-cpus=0-3 $name
    if ($LASTEXITCODE) {throw 'cannot increase CPU set'}
    Wait-MarmotCPU 4
    docker update --memory=1g --cpuset-cpus=0-1 $name
    if ($LASTEXITCODE) {throw 'cannot reduce CPU set'}
    $code=docker wait $name
    docker logs $name
    if ($code -ne '0') {throw 'CPU resize failed'}
} finally {
    docker rm -f $name
}
