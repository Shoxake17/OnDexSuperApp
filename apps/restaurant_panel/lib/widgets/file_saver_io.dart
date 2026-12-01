import 'dart:io';
import 'dart:typed_data';

import 'package:file_picker/file_picker.dart';

/// Saqlangan fayl yo'li; foydalanuvchi bekor qilsa `null`.
Future<String?> saveBytesAs({
  required String fileName,
  required Uint8List bytes,
  required String extension,
}) async {
  // file_picker 13: saveFile baytlarni O'ZI yozadi va Uri qaytaradi.
  final uri = await FilePicker.saveFile(
    dialogTitle: 'Saqlash',
    fileName: fileName,
    bytes: bytes,
    windowsOptions: const WindowsOptions(lockParentWindow: true),
  );
  if (uri == null) return null;
  if (uri.scheme != 'file') return uri.toString();
  var path = uri.toFilePath();
  // Foydalanuvchi kengaytmani o'chirib yozgan bo'lsa ham fayl ochiladigan
  // bo'lsin.
  if (!path.toLowerCase().endsWith('.$extension')) {
    path = (await File(path).rename('$path.$extension')).path;
  }
  return path;
}
