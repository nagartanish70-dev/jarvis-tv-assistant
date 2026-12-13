$ErrorActionPreference = 'Stop'
$cache = Join-Path $PSScriptRoot '../qa-evaluation'
$assets = Join-Path $PSScriptRoot 'assets/passage-ranker'
$native = Join-Path $PSScriptRoot 'lib/armeabi-v7a'
New-Item -ItemType Directory -Path $cache,$assets -Force | Out-Null

function Get-PinnedFile($name, $uri, $sha256) {
    $path = Join-Path $cache $name
    if (!(Test-Path -LiteralPath $path) -or (Get-FileHash -LiteralPath $path).Hash -ne $sha256) {
        Invoke-WebRequest -Uri $uri -OutFile $path
    }
    if ((Get-FileHash -LiteralPath $path).Hash -ne $sha256) { throw "Unexpected SHA-256 for $name" }
    return $path
}

$revision = '81d1926f67cb8eee2c2be17ca9f793c7c3bd20cc'
$model = "https://huggingface.co/cross-encoder/ms-marco-TinyBERT-L2-v2/resolve/$revision"
Copy-Item -LiteralPath (Get-PinnedFile 'reranker-int8.onnx' "$model/onnx/model_quint8_avx2.onnx" 'A1EBDFE09DC81382CFABE64DDCE946C1E75C9AFAEF0EC4E8D4F6D8274B23B48C') -Destination (Join-Path $assets 'reranker.onnx')
Copy-Item -LiteralPath (Get-PinnedFile 'vocab.txt' "$model/vocab.txt" '07ECED375CEC144D27C900241F3E339478DEC958F92FDDBC551F295C992038A3') -Destination $assets
$archive = Get-PinnedFile 'onnxruntime.aar' 'https://repo.maven.apache.org/maven2/com/microsoft/onnxruntime/onnxruntime-android/1.20.0/onnxruntime-android-1.20.0.aar' '07A8F71EF890AFED8C6087A56220E6D558A492804276EE2DD7CB7F6262242027'
$zip = [IO.Compression.ZipFile]::OpenRead((Resolve-Path -LiteralPath $archive).Path)
try {
    foreach ($binary in @('libonnxruntime.so','libonnxruntime4j_jni.so')) {
        [IO.Compression.ZipFileExtensions]::ExtractToFile($zip.GetEntry("jni/armeabi-v7a/$binary"), (Join-Path $native $binary), $true)
    }
    [IO.Compression.ZipFileExtensions]::ExtractToFile($zip.GetEntry('classes.jar'), (Join-Path $cache 'onnxruntime.jar'), $true)
} finally {
    $zip.Dispose()
}

foreach ($license in @(
    @{Name='MODEL-APACHE-2.0.txt'; Url='https://www.apache.org/licenses/LICENSE-2.0.txt'},
    @{Name='ONNXRUNTIME-LICENSE.txt'; Url='https://raw.githubusercontent.com/microsoft/onnxruntime/v1.20.0/LICENSE'},
    @{Name='ONNXRUNTIME-NOTICES.txt'; Url='https://raw.githubusercontent.com/microsoft/onnxruntime/v1.20.0/ThirdPartyNotices.txt'}
)) {
    $path = Join-Path $assets $license.Name
    if (!(Test-Path -LiteralPath $path)) { Invoke-WebRequest -Uri $license.Url -OutFile $path }
}
