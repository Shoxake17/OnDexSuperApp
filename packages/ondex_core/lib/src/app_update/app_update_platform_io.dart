import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'app_updater.dart';

/// Native tomoni ilovaning `MainActivity` sida (`com.ondex/app_update`):
/// `cacheDir`, `canInstall`, `openInstallSettings`, `install`. Kanal
/// ulanmagan ilovada (`MissingPluginException`) yangilovchi jim turadi.
const _channel = MethodChannel('com.ondex/app_update');

Future<bool> appSelfUpdateSupported() async {
  if (defaultTargetPlatform != TargetPlatform.android) return false;
  try {
    return await _channel.invokeMethod<String>('cacheDir') != null;
  } on MissingPluginException {
    return false;
  }
}

Future<bool> canInstallPackages() async => await _channel.invokeMethod<bool>('canInstall') ?? false;

Future<void> openInstallSettings() => _channel.invokeMethod<void>('openInstallSettings');

/// APK'ni ilovaning yopiq kesh papkasiga yuklaydi va yo'lini qaytaradi.
/// Tekshiruvdan o'tmasa fayl o'chiriladi.
Future<String> downloadApk(AppUpdater updater, AppUpdateInfo info, {void Function(double)? onProgress}) async {
  final dir = await _channel.invokeMethod<String>('cacheDir');
  if (dir == null) throw Exception('kesh papkasi topilmadi');
  final file = File('$dir/ondex-update-${info.build}.apk');
  final out = file.openWrite();
  try {
    await updater.download(info, write: out.add, onProgress: onProgress);
    await out.flush();
    await out.close();
    return file.path;
  } catch (_) {
    await out.close().catchError((_) {});
    if (file.existsSync()) file.deleteSync();
    rethrow;
  }
}

Future<void> installApk(String path) => _channel.invokeMethod<void>('install', {'path': path});
