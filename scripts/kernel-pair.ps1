# Isolated pair of Linux network namespaces, no Internet route.
$ErrorActionPreference='Stop'
$lab='marmot-'+[guid]::NewGuid().ToString('N')
function Invoke-LabDocker {
    docker @args
    if ($LASTEXITCODE) {throw "docker $args failed"}
}
try {
    Invoke-LabDocker network create --internal --ipv6 $lab
    Invoke-LabDocker volume create $lab
    Invoke-LabDocker run --pull=never --rm --network none -v "${PWD}/backend:/src:ro" -v "${PWD}/scripts:/tests:ro" -w /src -v marmot-gomod:/go/pkg/mod -v marmot-gobuild-cache:/root/.cache/go-build -v "${lab}:/out" -e GOTOOLCHAIN=local golang:1.27 sh -ec 'cp /tests/kernel_echo.go.txt /tmp/echo.go; go build -o /out/echo /tmp/echo.go; go build -o /out/tun ./cmd/marmot-tun'
    $left="$lab-a"
    $right="$lab-b"
    foreach ($side in $left,$right) {
        Invoke-LabDocker run --pull=never --rm -d --name $side --network $lab --cap-add NET_ADMIN -v "${lab}:/binlab:ro" golang:1.27 sleep 600
    }
    $a=(Invoke-LabDocker inspect $left|ConvertFrom-Json).NetworkSettings.Networks.$lab
    $b=(Invoke-LabDocker inspect $right|ConvertFrom-Json).NetworkSettings.Networks.$lab
    $i=0
    foreach($mode in 'xgre','gre','ipip','sit','ip6gre','fou-gre','gue-ipip'){
        $i++
        $extra=@()
        if($mode -eq 'xgre'){$extra=@('-gre-key','4294967295')}
        if($mode -in 'fou-gre','gue-ipip'){$extra=@('-kernel-port',(41000+$i))}
        $x=$a.IPAddress
        $y=$b.IPAddress
        if($mode -eq 'ip6gre'){$x=$a.GlobalIPv6Address;$y=$b.GlobalIPv6Address}
        $l="10.73.$i.1"
        $r="10.73.$i.2"
        if($mode -eq 'sit'){$l='fd73::1';$r='fd73::2'}
        Invoke-LabDocker exec -d $left sh -ec 'exec /binlab/tun "$@" >/tmp/link.log 2>&1' sh -kernel $mode -name "mt$i" -outer-local $x -outer-peer $y -local $l -peer $r @extra
        Invoke-LabDocker exec -d $right sh -ec 'exec /binlab/tun "$@" >/tmp/link.log 2>&1' sh -kernel $mode -name "mt$i" -outer-local $y -outer-peer $x -local $r -peer $l @extra
        foreach($side in $left,$right){
            Invoke-LabDocker exec $side sh -ec 'for n in 1 2 3 4 5; do if test -d "/sys/class/net/$1"; then exit 0; fi; sleep 1; done; cat /tmp/link.log; exit 1' sh "mt$i"
        }
        Invoke-LabDocker exec -d $right /binlab/echo "[$r]:43210" "[$l]:43210" echo
        Invoke-LabDocker exec $left /binlab/echo "[$l]:43210" "[$r]:43210" send
        foreach($side in $left,$right){
            Invoke-LabDocker exec $side pkill -TERM -x tun
            Invoke-LabDocker exec $side sh -ec 'for n in 1 2 3 4 5; do if [ ! -d "/sys/class/net/$1" ]; then exit 0; fi; sleep 1; done; exit 1' sh "mt$i"
        }
        Write-Output "PASS $mode"
    }
} finally {
    docker rm -f "$lab-a" "$lab-b"
    docker network rm $lab
    docker volume rm $lab
}
