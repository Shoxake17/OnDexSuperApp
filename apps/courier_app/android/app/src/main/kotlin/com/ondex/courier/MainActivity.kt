package com.ondex.courier

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File

/// Ilova o'zini yangilashi uchun APK'ni o'rnatish oynasiga beradigan
/// FileProvider (ONDEXECOSY-663). O'z sinfi - boshqa plaginlarning
/// FileProvider'i bilan manifestda to'qnashmaydi.
class AppUpdateFileProvider : FileProvider()

class MainActivity : FlutterActivity() {
    private fun updatesDir(): File = File(cacheDir, "updates").apply { mkdirs() }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        // "Orqaga" tugmasi ilovani YOPMAYDI — fonga o'tkazadi (Yandex Pro
        // kabi). Avval Android Activity'ni yo'q qilardi: Flutter jarayoni,
        // WebSocket va joylashuv oqimi to'xtardi, kuryer "liniyada" bo'lsa
        // ham taklif kelmasdi, ko'rilayotgan taklif esa yo'qolardi.
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "com.ondex.courier/app")
            .setMethodCallHandler { call, result ->
                if (call.method == "moveToBack") {
                    result.success(moveTaskToBack(true))
                } else {
                    result.notImplemented()
                }
            }

        // Ilova o'zini yangilashi (ondex_core `app_update_platform_io.dart`).
        // APK'ning imzosi, SHA-256 i va hajmi Dart tomonida tekshirilgan;
        // Android esa o'rnatishda imzo sertifikati shu ilovaniki ekanini
        // o'zi tekshiradi. Faqat ilovaning yopiq kesh papkasidagi fayl.
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "com.ondex/app_update")
            .setMethodCallHandler { call, result ->
                try {
                    when (call.method) {
                        "cacheDir" -> result.success(updatesDir().absolutePath)
                        "canInstall" -> result.success(
                            Build.VERSION.SDK_INT < Build.VERSION_CODES.O ||
                                packageManager.canRequestPackageInstalls()
                        )
                        "openInstallSettings" -> {
                            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                                startActivity(
                                    Intent(
                                        Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                                        Uri.parse("package:$packageName")
                                    )
                                )
                            }
                            result.success(null)
                        }
                        "install" -> {
                            val dir = updatesDir().canonicalFile
                            val file = File(call.argument<String>("path") ?: "").canonicalFile
                            if (file.parentFile != dir || !file.name.endsWith(".apk") || !file.isFile) {
                                result.error("bad_path", "APK faqat yangilanish papkasidan", null)
                                return@setMethodCallHandler
                            }
                            val uri = FileProvider.getUriForFile(this, "$packageName.appupdate", file)
                            startActivity(
                                Intent(Intent.ACTION_VIEW)
                                    .setDataAndType(uri, "application/vnd.android.package-archive")
                                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
                            )
                            result.success(null)
                        }
                        else -> result.notImplemented()
                    }
                } catch (e: Exception) {
                    result.error("app_update", e.message, null)
                }
            }
    }
}