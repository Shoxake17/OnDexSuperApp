import 'package:file_picker/file_picker.dart';

import 'models.dart';

/// Chatga yuborish uchun rasm tanlash oynasi (Windows/web).
///
/// Hajm fayl O'QILISHIDAN OLDIN tekshiriladi: 2 GB video tanlab
/// qo'yilsa ham panel uni xotiraga yuklab qotib qolmaydi.
/// Shakl (JPG/PNG/WEBP imzosi) keyin `validateSupportImage` da tekshiriladi.
Future<SupportImageDraft?> pickSupportImage() async {
  final f = await FilePicker.pickFile(
    type: FileType.custom,
    allowedExtensions: kSupportImageExtensions,
    dialogTitle: 'Rasm tanlang',
  );
  if (f == null) return null;
  // Hajm O'QISHDAN OLDIN: picker bilgan uzunlik, bo'lmasa diskdan.
  final size = f.lengthSync() ?? await f.length();
  if (size != null && size > kSupportMaxImageBytes) {
    throw const SupportImageException('Rasm 10 MB dan oshmasligi kerak');
  }
  final bytes = await f.readAsBytes();
  if (bytes.length > kSupportMaxImageBytes) {
    throw const SupportImageException('Rasm 10 MB dan oshmasligi kerak');
  }
  if (bytes.isEmpty) {
    throw const SupportImageException('Rasmni o\'qib bo\'lmadi');
  }
  return SupportImageDraft(bytes: bytes, filename: f.name);
}
