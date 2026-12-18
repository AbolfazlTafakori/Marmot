param([Parameter(Mandatory)][string]$Xray, [int]$Count=3)
$ErrorActionPreference='Stop'
$root=Split-Path $PSScriptRoot
$work=New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ("marmot-pair-"+[guid]::NewGuid()))
$oldXray=$env:MARMOT_TEST_XRAY
$oldRenderer=$env:MARMOT_TEST_RENDERER
try {
 $env:MARMOT_TEST_XRAY=(Resolve-Path -LiteralPath $Xray).Path
 $env:MARMOT_TEST_RENDERER=Join-Path $work.FullName 'renderer.exe'
 $backend=Join-Path $root 'backend'
 $virtual=Join-Path $backend 'internal/node/carrier_pair_test.go'
 $probe=Join-Path $PSScriptRoot 'carrier_pair_test.go.txt'
 $overlay=Join-Path $work.FullName 'overlay.json'
 [IO.File]::WriteAllText($overlay,(@{Replace=@{$virtual=$probe}}|ConvertTo-Json))
 go -C $backend build -o $env:MARMOT_TEST_RENDERER ./cmd/marmot-carrier
 if($LASTEXITCODE){throw 'renderer build failed'}
 go -C $backend test "-overlay=$overlay" "-count=$Count" -run '^TestExternalCarrierPair$' -v ./internal/node
 if($LASTEXITCODE){throw 'carrier pair test failed'}
} finally {
 $env:MARMOT_TEST_XRAY=$oldXray
 $env:MARMOT_TEST_RENDERER=$oldRenderer
 foreach($file in 'renderer.exe','overlay.json'){
  Remove-Item -LiteralPath (Join-Path $work.FullName $file) -ErrorAction SilentlyContinue
 }
 [IO.Directory]::Delete($work.FullName)
}
