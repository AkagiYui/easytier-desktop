# Run only in an isolated Windows CI account. Never launch the network helper.
$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:LOCALAPPDATA 'Programs\EasyTier Desktop'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\EasyTierDesktop'
$menu = Join-Path ([Environment]::GetFolderPath('Programs')) 'EasyTier Desktop.lnk'
$desktop = Join-Path ([Environment]::GetFolderPath('DesktopDirectory')) 'EasyTier Desktop.lnk'
$exe = Join-Path $dir 'EasyTier Desktop.exe'
$uninstaller = Join-Path $dir 'Uninstall.exe'
$setup = (Get-Item '.\EasyTier-Desktop-*-Setup.exe').FullName
$expected = (Get-FileHash '.\EasyTier-Desktop-*-Portable.exe').Hash
$version = (Get-Item $setup).VersionInfo.ProductVersion
if (!$version -or (Split-Path -Leaf $setup) -ne "EasyTier-Desktop-$version-Windows-x64-Setup.exe") {
    throw 'Setup version does not match its filename'
}
foreach ($path in @($dir, $key, $menu, $desktop)) {
    if (Test-Path $path) { throw "Expected clean runner, found $path" }
}
function Invoke-Installer([string]$Path) {
    $process = Start-Process -FilePath $Path -ArgumentList '/S' -PassThru -Wait
    if ($process.ExitCode -ne 0) { throw "Installer exited with $($process.ExitCode)" }
}
Invoke-Installer $setup
$sentinel = Join-Path $dir 'keep.me'
Set-Content $sentinel 'foreign file'
Invoke-Installer $setup
if ((Get-FileHash $exe).Hash -ne $expected) { throw 'Installed payload changed' }
if ((Get-Item $exe).VersionInfo.ProductVersion -ne $version -or (Get-ItemProperty $key).DisplayVersion -ne $version) {
    throw 'Installed application version mismatch'
}
if ((Get-ItemProperty $key).UninstallString -ne ('"' + $uninstaller + '"')) {
    throw 'Incorrect uninstall command'
}
$shell = New-Object -ComObject WScript.Shell
foreach ($link in @($desktop, $menu)) {
    if ($shell.CreateShortcut($link).TargetPath -ne $exe) { throw "Wrong shortcut $link" }
}
Invoke-Installer $uninstaller
foreach ($path in @($key, $exe, $desktop, $menu, $uninstaller)) {
    if (Test-Path $path) { throw "Uninstall left $path" }
}
if (!(Test-Path $sentinel)) { throw 'Uninstall removed an unrelated file' }
Write-Host 'Install, reinstall, shortcuts, payload, uninstall and file preservation passed.'
