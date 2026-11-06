# Tries what a release installs on a Windows runner (docs/adr/0022-release.md):
# installs dist/release/assets' installer silently, starts the app, checks that
# it opens a window at the version in mygo.json, closes it, and uninstalls.
# Writes app.log and screen.png into the directory given.
#
# It changes the user's Start menu and uninstall entries: for a throwaway
# machine. The app runs with its own data directory, and connects to nothing.
param([Parameter(Mandatory = $true)][string]$Out)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing, System.Windows.Forms

function Wait-Until([string]$What, [int]$Seconds, [scriptblock]$Done) {
	$deadline = (Get-Date).AddSeconds($Seconds)
	while (-not (& $Done)) {
		if ((Get-Date) -gt $deadline) { throw "gave up after $Seconds s: $What" }
		Start-Sleep -Milliseconds 500
	}
}

function Save-Screen([string]$Path) {
	$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
	$image = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
	$graphics = [System.Drawing.Graphics]::FromImage($image)
	$graphics.CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
	$image.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png)
	$graphics.Dispose()
	$image.Dispose()
}

New-Item -ItemType Directory -Force -Path $Out | Out-Null
$Out = (Resolve-Path $Out).Path
$version = (Get-Content mygo.json -Raw | ConvertFrom-Json).version
$installer = "dist\release\assets\phroura-setup-$version-amd64.exe"
$dir = Join-Path $env:LOCALAPPDATA 'Programs\phroura'
$exe = Join-Path $dir 'phroura.exe'

Write-Host "installing $installer"
$setup = Start-Process -FilePath $installer -ArgumentList '/S' -PassThru -Wait
if ($setup.ExitCode -ne 0) { throw "the installer exited with $($setup.ExitCode)" }
foreach ($file in @($exe, (Join-Path $dir 'ghostty-vt.dll'), (Join-Path $dir 'Uninstall.exe'))) {
	if (-not (Test-Path $file)) { throw "not installed: $file" }
}
$entry = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\io.github.glasden.phroura'
if ($entry.DisplayName -ne 'Phroura' -or $entry.DisplayVersion -ne $version) {
	throw "Settings > Apps would show $($entry.DisplayName) $($entry.DisplayVersion)"
}

# Closing the window quits at once, without the dialog that asks (ADR-0020).
$data = Join-Path $Out 'data'
New-Item -ItemType Directory -Force -Path $data | Out-Null
Set-Content -Path (Join-Path $data 'settings.json') -Value '{"version":1,"general":{"closeAction":"quit"}}'
$log = Join-Path $Out 'app.log'

Write-Host "starting $exe"
$app = Start-Process -FilePath $exe -ArgumentList '-data', "`"$data`"", '-log', "`"$log`"" -PassThru
$null = $app.Handle # keeps the exit code readable after it ends
Wait-Until 'the main window' 60 {
	if ($app.HasExited) { throw "the app exited with $($app.ExitCode)" }
	$app.Refresh()
	$app.MainWindowHandle -ne [IntPtr]::Zero
}
# Long enough to have drawn, and to crash if it is going to.
Start-Sleep -Seconds 10
if ($app.HasExited) { throw "the app exited with $($app.ExitCode)" }
Save-Screen (Join-Path $Out 'screen.png')

if (-not (Select-String -Path $log -SimpleMatch "phroura $version" -Quiet)) {
	throw "the log does not say version $version"
}

Write-Host 'closing the window'
$null = $app.CloseMainWindow()
if (-not $app.WaitForExit(30000)) { throw 'the app did not end after its window closed' }
if ($app.ExitCode -ne 0) { throw "the app exited with $($app.ExitCode)" }
Get-Content $log | Write-Host

Write-Host 'uninstalling'
Start-Process -FilePath (Join-Path $dir 'Uninstall.exe') -ArgumentList '/S' -Wait
# The uninstaller runs from a copy of itself, and returns before it is done.
Wait-Until 'the uninstaller' 60 { -not (Test-Path $exe) }
Write-Host 'ok'
