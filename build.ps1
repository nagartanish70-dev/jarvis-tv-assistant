$ErrorActionPreference="Stop"
Push-Location $PSScriptRoot
try {
  go test ./boot
  if ($LASTEXITCODE) { throw "Go tests failed" }
  & {
    $saved = @($env:GOOS,$env:GOARCH,$env:GOARM,$env:CGO_ENABLED)
    try {
      $env:GOOS="linux"
      $env:GOARCH="arm"
      $env:GOARM="7"
      $env:CGO_ENABLED="0"
      go build -trimpath -ldflags="-s -w" -o boot/lib/armeabi-v7a/libvoice.so ./boot
      if ($LASTEXITCODE) { throw "Go build failed" }
    } finally {
      $env:GOOS,$env:GOARCH,$env:GOARM,$env:CGO_ENABLED=$saved
    }
  }
  Set-Location boot
  ./make.ps1
  if ($LASTEXITCODE) { throw "APK build failed" }
} finally { Pop-Location }
