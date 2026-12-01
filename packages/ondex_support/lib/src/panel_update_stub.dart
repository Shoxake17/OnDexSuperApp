import 'dart:typed_data';

/// Web / boshqa platformalar: o'zini yangilash yo'q (brauzer har ochilishda
/// yangi versiyani oladi).
bool get panelSelfUpdateSupported => false;

/// Panel papkasiga yozib bo'ladimi (Windows'dagina ma'noli).
Future<bool> panelDirWritable() async => false;

Future<void> installPanelUpdate(Uint8List zip, String exeName) async {
  throw UnsupportedError('Bu platformada panel o\'zini yangilay olmaydi');
}
