import 'app_updater.dart';

/// Veb va boshqa nishonlar: ilova o'zini yangilamaydi.
Future<bool> appSelfUpdateSupported() async => false;

Future<bool> canInstallPackages() async => false;

Future<void> openInstallSettings() async {}

Future<String> downloadApk(AppUpdater updater, AppUpdateInfo info, {void Function(double)? onProgress}) =>
    throw UnsupportedError('bu platformada ilova o\'zini yangilamaydi');

Future<void> installApk(String path) async {}
