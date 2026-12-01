import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

/// Faqat Windows: panel zip'dan ishlaydi va o'z papkasini almashtira oladi.
bool get panelSelfUpdateSupported => Platform.isWindows;

String get _appDir => File(Platform.resolvedExecutable).parent.path;

/// Panel papkasiga yozib bo'ladimi. `Program Files` kabi joyda oddiy
/// foydalanuvchi yoza olmaydi - unda yangilanish boshlanmaydi va panel
/// aniq sabab ko'rsatadi (yarim almashtirilgan papka qolmasin).
Future<bool> panelDirWritable() async {
  try {
    final probe = File('$_appDir${Platform.pathSeparator}.ondex-write-test');
    await probe.writeAsString('ok', flush: true);
    await probe.delete();
    return true;
  } catch (_) {
    return false;
  }
}

/// ┌─ O'RNATISH QANDAY ISHLAYDI ───────────────────────────────────────┐
/// Ishlab turgan .exe o'zini almashtira olmaydi (Windows faylni band
/// qiladi). Shuning uchun:
///   1. tekshirilgan zip %TEMP% ga yoziladi;
///   2. kichik PowerShell skripti alohida jarayon sifatida ishga
///      tushadi va panel yopilishini kutadi;
///   3. skript joriy papkani zaxiralaydi, zip'ni ochib ustidan
///      ko'chiradi (`robocopy /E` - foydalanuvchining boshqa fayllari
///      O'CHIRILMAYDI), xato bo'lsa zaxiradan tiklaydi;
///   4. panelni qayta ochadi.
/// Xato bo'lsa log: %TEMP%\ondex-panel-update.log.
/// Skript matni statik, qiymatlar argument sifatida uzatiladi (shell
/// orqali emas) - ichiga hech narsa "yopishtirilmaydi".
/// └───────────────────────────────────────────────────────────────────┘
const _script = r'''
param([int]$ParentPid, [string]$Zip, [string]$Dest, [string]$Exe)
$ErrorActionPreference = 'Stop'
$log = Join-Path $env:TEMP 'ondex-panel-update.log'
function Log($m) { "$(Get-Date -Format s) $m" | Out-File -FilePath $log -Append -Encoding utf8 }
$stamp = [guid]::NewGuid().ToString('N')
$tmp = Join-Path $env:TEMP "ondex-update-$stamp"
$bak = Join-Path $env:TEMP "ondex-backup-$stamp"
try {
  Wait-Process -Id $ParentPid -Timeout 90 -ErrorAction SilentlyContinue
  Start-Sleep -Milliseconds 500
  Expand-Archive -LiteralPath $Zip -DestinationPath $tmp -Force
  if (-not (Test-Path (Join-Path $tmp $Exe))) { throw "zip ichida $Exe yo'q" }
  robocopy $Dest $bak /E /R:2 /W:1 /NFL /NDL /NJH /NJS /NP | Out-Null
  if ($LASTEXITCODE -ge 8) { throw "zaxira olinmadi (robocopy $LASTEXITCODE)" }
  robocopy $tmp $Dest /E /R:5 /W:2 /NFL /NDL /NJH /NJS /NP | Out-Null
  if ($LASTEXITCODE -ge 8) {
    $code = $LASTEXITCODE
    robocopy $bak $Dest /E /R:5 /W:2 /NFL /NDL /NJH /NJS /NP | Out-Null
    throw "nusxalanmadi (robocopy $code) - eski versiya tiklandi"
  }
  Log "yangilandi: $Dest"
} catch {
  Log "XATO: $_"
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath $bak -Recurse -Force -ErrorAction SilentlyContinue
  Remove-Item -LiteralPath $Zip -Force -ErrorAction SilentlyContinue
  Start-Process -FilePath (Join-Path $Dest $Exe) -WorkingDirectory $Dest
}
''';

Future<void> installPanelUpdate(Uint8List zip, String exeName) async {
  final tmp = Directory.systemTemp.path;
  final stamp = DateTime.now().millisecondsSinceEpoch;
  final zipFile = File('$tmp${Platform.pathSeparator}ondex-panel-$stamp.zip');
  await zipFile.writeAsBytes(zip, flush: true);
  final ps1 = File('$tmp${Platform.pathSeparator}ondex-panel-update-$stamp.ps1');
  // BOM bilan: Windows PowerShell 5.1 BOM'siz UTF-8 ni ANSI deb o'qiydi.
  await ps1.writeAsBytes([0xEF, 0xBB, 0xBF, ...utf8.encode(_script)], flush: true);
  await Process.start(
    'powershell.exe',
    [
      '-NoProfile', '-ExecutionPolicy', 'Bypass', '-WindowStyle', 'Hidden',
      '-File', ps1.path,
      '-ParentPid', '$pid',
      '-Zip', zipFile.path,
      '-Dest', _appDir,
      '-Exe', exeName,
    ],
    mode: ProcessStartMode.detached,
  );
  exit(0);
}
