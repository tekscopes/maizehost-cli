# Installs the maizehost CLI on Windows (PowerShell 5.1 or later; no administrator rights needed):
#
#   irm https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.ps1 | iex
#
# Settings (environment):
#   MAIZEHOST_VERSION        a version such as 1.2.0 (default: latest)
#   MAIZEHOST_DOWNLOAD_BASE  where the release files are (default: the CLI's GitHub releases):
#                              latest    -> $BASE/latest/download/<file>
#                              a version -> $BASE/download/v<version>/<file>
#   MAIZEHOST_INSTALL_DIR    where to put maizehost.exe (default: %LOCALAPPDATA%\maizehost\bin)
#   MAIZEHOST_NO_MODIFY_PATH set to anything to leave your PATH setting alone
#
# Downloads maizehost_windows_<arch>.zip and checksums.txt, checks the SHA-256 and installs maizehost.exe. When the
# folder isn't on your PATH, it's added to your user PATH (once; not in CI) and to this window's, so maizehost works
# straight away. Run through `iex`, so it never calls exit: a failure is reported and your window stays open.

function Install-Maizehost {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads very slow in Windows PowerShell
    # Windows PowerShell 5.1 may not offer TLS 1.2 by default; GitHub needs it.
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch { }

    $releases = 'https://github.com/tekscopes/maizehost-cli/releases'
    $base = if ($env:MAIZEHOST_DOWNLOAD_BASE) { $env:MAIZEHOST_DOWNLOAD_BASE.TrimEnd('/') } else { $releases }
    $version = if ($env:MAIZEHOST_VERSION) { $env:MAIZEHOST_VERSION } else { 'latest' }

    # The processor: the OS's own, so 64-bit PowerShell emulated on an ARM PC still gets the ARM build.
    $osArch = $null
    try { $osArch = [string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture } catch { }
    if (-not $osArch) {
        $osArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    }
    switch -Regex ($osArch) {
        '^(Arm64|ARM64)$' { $arch = 'arm64' }
        '^(X64|AMD64)$' { $arch = 'amd64' }
        default { throw "no build for this processor ($osArch); builds are for 64-bit Intel/AMD and ARM" }
    }

    $url = if ($version -eq 'latest') { "$base/latest/download" } else { "$base/download/v$($version.TrimStart('v'))" }
    $file = "maizehost_windows_$arch.zip"
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("maizehost-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Force -Path $tmp | Out-Null
    try {
        Write-Host "Downloading maizehost ($version, windows/$arch)..."
        $zip = Join-Path $tmp $file
        $sums = Join-Path $tmp 'checksums.txt'
        try { Invoke-WebRequest -UseBasicParsing -Uri "$url/$file" -OutFile $zip } catch { throw "couldn't download $url/$file" }
        try { Invoke-WebRequest -UseBasicParsing -Uri "$url/checksums.txt" -OutFile $sums } catch { throw "couldn't download $url/checksums.txt" }

        $want = $null
        foreach ($line in Get-Content $sums) {
            $parts = $line -split '\s+', 2
            if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $file) { $want = $parts[0].ToLower() }
        }
        if (-not $want) { throw "checksums.txt has no entry for $file" }
        $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLower()
        if ($want -ne $got) { throw "the download's checksum doesn't match ($file). Nothing was installed." }

        $unpacked = Join-Path $tmp 'unpacked'
        Expand-Archive -Path $zip -DestinationPath $unpacked -Force
        $exe = Join-Path $unpacked 'maizehost.exe'
        if (-not (Test-Path $exe)) { throw "$file has no maizehost.exe" }

        $dir = if ($env:MAIZEHOST_INSTALL_DIR) { $env:MAIZEHOST_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'maizehost\bin' }
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $target = Join-Path $dir 'maizehost.exe'
        try { Copy-Item -Path $exe -Destination $target -Force } catch {
            throw "couldn't write $target (is maizehost running? close it and try again)"
        }
    } finally {
        Remove-Item -Recurse -Force -Path $tmp -ErrorAction SilentlyContinue
    }

    $env:MAIZEHOST_NO_UPDATE_CHECK = '1'
    $installed = $null
    try { $installed = (& $target version 2>$null | Select-Object -First 1) } catch { }
    Remove-Item Env:\MAIZEHOST_NO_UPDATE_CHECK -ErrorAction SilentlyContinue
    if (-not $installed) { $installed = 'maizehost' }
    Write-Host "Installed $installed to $target"

    $onPath = {
        param($list)
        $want = $dir.TrimEnd('\')
        foreach ($entry in ($list -split ';')) {
            if ($entry -and [Environment]::ExpandEnvironmentVariables($entry).TrimEnd('\') -eq $want) { return $true }
        }
        return $false
    }
    if (-not (& $onPath $env:Path)) {
        $env:Path = "$dir;$env:Path" # this window
        if ($env:GITHUB_PATH) { Add-Content -Path $env:GITHUB_PATH -Value $dir } # later steps of a GitHub Actions job
    }
    # The user PATH as stored, %VARIABLES% kept: rewriting it expanded would change the user's other entries.
    $key = $null
    try { $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true) } catch { }
    $userPath = if ($key) {
        [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    } else {
        [string][Environment]::GetEnvironmentVariable('Path', 'User')
    }
    if (& $onPath $userPath) { return }
    if ($env:MAIZEHOST_NO_MODIFY_PATH -or $env:CI) {
        Write-Host "Add $dir to your PATH to run maizehost from new windows too."
        return
    }
    $newPath = if ($userPath) { "$($userPath.TrimEnd(';'));$dir" } else { $dir }
    if ($key) {
        $key.SetValue('Path', $newPath, [Microsoft.Win32.RegistryValueKind]::ExpandString)
        $key.Close()
        # Tell Windows the environment changed, so windows opened from now on see it: setting any user variable
        # through .NET announces the change.
        [Environment]::SetEnvironmentVariable('MAIZEHOST_INSTALL_TMP', '1', 'User')
        [Environment]::SetEnvironmentVariable('MAIZEHOST_INSTALL_TMP', $null, 'User')
    } else {
        [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
    }
    Write-Host "Added $dir to your PATH. maizehost works in this window and in new ones."
}

try {
    Install-Maizehost
} catch {
    Write-Host "maizehost install: $($_.Exception.Message)" -ForegroundColor Red
}
