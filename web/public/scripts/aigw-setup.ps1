$ErrorActionPreference = 'Stop'

# Windows PowerShell 5.1 uses ServicePointManager for web requests.
$protocol = [Net.SecurityProtocolType]::Tls12
if ([Enum]::IsDefined([Net.SecurityProtocolType], 'Tls13')) {
  $protocol = $protocol -bor [Net.SecurityProtocolType]::Tls13
}
[Net.ServicePointManager]::SecurityProtocol = $protocol
try { [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false) } catch { }

$scriptVersion = '2026.12.07'
$tomliWheel = 'tomli-2.2.1-py3-none-any.whl'
$pythonVersion = '3.13.15'

function Fail([string]$Message) {
  throw "[aigw] $Message"
}

function Invoke-SetupDownload([uri]$Uri, [string]$OutFile, [string]$Label, [int]$TimeoutSec) {
  if ($Uri.UserInfo -or ($Uri.Scheme -ne 'https' -and -not ($Uri.Scheme -eq 'http' -and $Uri.IsLoopback))) {
    Fail "$Label requires an HTTPS or loopback HTTP download URL."
  }

  $partial = "$OutFile.part"
  $previousProgress = $ProgressPreference
  try {
    $ProgressPreference = 'SilentlyContinue'
    for ($attempt = 1; $attempt -le 3; $attempt++) {
      try {
        Write-Host "[aigw] Downloading $Label ($attempt/3)"
        Invoke-WebRequest -UseBasicParsing -Uri $Uri -OutFile $partial -TimeoutSec $TimeoutSec -MaximumRedirection 0
        if ((Get-Item -LiteralPath $partial).Length -eq 0) { Fail "$Label download is empty." }
        Move-Item -LiteralPath $partial -Destination $OutFile -Force
        return
      } catch {
        if ($attempt -eq 3) { Fail "$Label download failed. Check the network and download URL." }
        Remove-Item -LiteralPath $partial -Force -ErrorAction SilentlyContinue
        Start-Sleep -Seconds $attempt
      }
    }
  } finally {
    $ProgressPreference = $previousProgress
    Remove-Item -LiteralPath $partial -Force -ErrorAction SilentlyContinue
  }
}

function Test-Python([string]$Python) {
  try {
    & $Python -c "import sys; raise SystemExit(0 if sys.version_info >= (3, 8) else 1)" *> $null
    return ($LASTEXITCODE -eq 0)
  } catch {
    return $false
  }
}

function Find-Python {
  foreach ($candidate in @('py', 'python', 'python3')) {
    $command = Get-Command $candidate -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -ne $command -and (Test-Python $command.Source)) {
      Write-Host '[aigw] Using system Python'
      return $command.Source
    }
  }
  return $null
}

function Get-PortablePython([string]$TempRoot) {
  $architecture = $env:PROCESSOR_ARCHITEW6432
  if (-not $architecture) { $architecture = $env:PROCESSOR_ARCHITECTURE }
  switch ($architecture) {
    'ARM64' {
      $asset = "python-$pythonVersion-embed-arm64.zip"
      $sha256 = 'cd992cbfb33be433ff20f150691595efb2862e56f4f1bec684c6077d4775af8e'
    }
    'x86' {
      $asset = "python-$pythonVersion-embed-win32.zip"
      $sha256 = '3f5506367943d16dffa89f0ea140ebf04481a80611eb119e76e95aea8c79f5ce'
    }
    'AMD64' {
      $asset = "python-$pythonVersion-embed-amd64.zip"
      $sha256 = 'd1f04d990aee1253d8569e8e5104e30fa9f5fa830899f14843448872d936a2cf'
    }
    default { Fail 'Unsupported Windows architecture. Install Python 3.8 or newer.' }
  }

  $archive = Join-Path $TempRoot $asset
  $sources = @(
    @{ Uri = "https://repo.huaweicloud.com/python/$pythonVersion/$asset"; Label = 'portable Python (Huawei Cloud mirror)' },
    @{ Uri = "https://cdn.npmmirror.com/binaries/python/$pythonVersion/$asset"; Label = 'portable Python (npmmirror)' },
    @{ Uri = "https://www.python.org/ftp/python/$pythonVersion/$asset"; Label = 'portable Python (python.org)' }
  )
  $verified = $false
  foreach ($source in $sources) {
    Remove-Item -LiteralPath $archive -Force -ErrorAction SilentlyContinue
    try {
      Invoke-SetupDownload $source.Uri $archive $source.Label 300
    } catch {
      Write-Host "[aigw] $($source.Label) unavailable, trying next download source."
      continue
    }
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $archive).Hash.ToLowerInvariant() -eq $sha256) {
      $verified = $true
      break
    }
    Remove-Item -LiteralPath $archive -Force -ErrorAction SilentlyContinue
    Write-Host "[aigw] $($source.Label) SHA-256 verification failed, trying next download source."
  }
  if (-not $verified) {
    Fail 'Portable Python download or SHA-256 verification failed across all sources. Check the network or install Python 3.8 or newer.'
  }
  $runtime = Join-Path $TempRoot 'python'
  Expand-Archive -LiteralPath $archive -DestinationPath $runtime
  $pythonPath = Join-Path $runtime 'python.exe'
  if (-not (Test-Python $pythonPath)) { Fail 'Portable Python could not start.' }
  return $pythonPath
}

$forward = @($args)
$index = 0
$endpoint = $env:AIGW_SETUP_ENDPOINT
$apiKey = $env:AIGW_SETUP_API_KEY
$agent = $env:AIGW_SETUP_AGENT
if ($forward.Count -gt $index -and $forward[$index] -match '^https?://') {
  $endpoint = $forward[$index]
  $index += 1
  if ($forward.Count -gt $index -and -not ([string]$forward[$index]).StartsWith('-')) {
    $apiKey = $forward[$index]
    $index += 1
  }
}
if ($forward.Count -gt $index -and -not ([string]$forward[$index]).StartsWith('-')) {
  $agent = $forward[$index]
  $index += 1
}
if (-not $agent) { $agent = 'codex' }
$forward = @($forward | Select-Object -Skip $index)

# Windows PowerShell 5.1 can strip embedded quotes from native arguments.
# A PowerShell script can also receive an unquoted comma-separated value as an array.
$models = $null
$helperArgs = @(
  for ($index = 0; $index -lt $forward.Count; $index += 1) {
    $argument = $forward[$index] -join ','
    if ($argument -ceq '--') {
      $forward | Select-Object -Skip $index
      break
    }
    if ($argument.StartsWith('--models=', [StringComparison]::Ordinal)) {
      $models = $argument.Substring('--models='.Length)
    } elseif ($argument -ceq '--models') {
      $index += 1
      if ($index -ge $forward.Count -or ($forward[$index] -join ',') -cmatch '^(--|-h$)') {
        Fail '--models requires a comma-separated value.'
      }
      $models = $forward[$index] -join ','
    } else {
      $argument
    }
  }
)

$helperUrl = $env:AIGW_SETUP_PY_URL
if (-not $helperUrl) {
  if (-not $endpoint) { Fail 'Set AIGW_SETUP_ENDPOINT or AIGW_SETUP_PY_URL.' }
  $root = $endpoint.TrimEnd('/') -creplace '/v1(beta)?$', ''
  $helperUrl = "$root/scripts/aigw-setup.py"
}

$tempRoot = Join-Path ([IO.Path]::GetTempPath()) ("aigw-setup-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tempRoot | Out-Null
try {
  Write-Host "[aigw] Setup version $scriptVersion"
  $python = Find-Python
  if ($null -eq $python) { $python = Get-PortablePython $tempRoot }
  $helper = Join-Path $tempRoot 'aigw-setup.py'
  Invoke-SetupDownload $helperUrl $helper 'configuration helper' 60
  $hasTomllib = $false
  try {
    & $python -c 'import tomllib' *> $null
    $hasTomllib = $LASTEXITCODE -eq 0
  } catch { }
  if (-not $hasTomllib) {
    $tomliUrl = [uri]::new([uri]$helperUrl, $tomliWheel)
    Invoke-SetupDownload $tomliUrl (Join-Path $tempRoot $tomliWheel) 'TOML parser' 60
  }
  $previousEndpoint = $env:AIGW_SETUP_ENDPOINT
  $previousApiKey = $env:AIGW_SETUP_API_KEY
  $previousAgent = $env:AIGW_SETUP_AGENT
  $previousModels = $env:AIGW_SETUP_OPENCODE_MODELS
  try {
    $env:AIGW_SETUP_ENDPOINT = $endpoint
    $env:AIGW_SETUP_API_KEY = $apiKey
    $env:AIGW_SETUP_AGENT = $agent
    if ($null -ne $models) {
      $env:AIGW_SETUP_OPENCODE_MODELS = $models
      # PowerShell 5.1 removes environment variables set to an empty string.
      if ($models -ceq '') { $helperArgs = @('--models=') + $helperArgs }
    }
    & $python $helper @helperArgs
    if ($LASTEXITCODE -ne 0) { Fail "Configuration helper exited with code $LASTEXITCODE." }
  } finally {
    $env:AIGW_SETUP_ENDPOINT = $previousEndpoint
    $env:AIGW_SETUP_API_KEY = $previousApiKey
    $env:AIGW_SETUP_AGENT = $previousAgent
    $env:AIGW_SETUP_OPENCODE_MODELS = $previousModels
  }
} finally {
  Remove-Item -LiteralPath $tempRoot -Recurse -Force -ErrorAction SilentlyContinue
}
