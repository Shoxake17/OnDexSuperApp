// Qo'riqchi: super ilova va uning xizmat modullarida rang FAQAT
// `AppPalette` dan olinadi (ONDEXECOSY-640). Ekranga `Color(0xFF...)`
// yoki `Colors.grey/red/green/orange/blue` yozilsa shu test yiqiladi —
// aks holda brend rangi yana bir necha qiymatga bo'linib ketadi.
//
// Yangi rang kerakmi? `packages/ondex_core/lib/src/app_palette.dart` ga
// VAZIFA nomi bilan token qo'shing va o'shani ishlating.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

final _hex = RegExp(r'Color\(0x[0-9A-Fa-f]{8}\)');
final _named = RegExp(r'Colors\.(grey|red|green|orange|blue|amber|deepOrange)\b');

void main() {
  test('xizmat modullarida qattiq yozilgan rang yo\'q', () {
    final roots = ['lib', '../../packages/ondex_menu/lib'];
    final offenders = <String>[];
    for (final root in roots) {
      final dir = Directory(root);
      expect(dir.existsSync(), isTrue, reason: '$root topilmadi');
      for (final f in dir.listSync(recursive: true).whereType<File>()) {
        if (!f.path.endsWith('.dart')) continue;
        final lines = f.readAsLinesSync();
        for (var i = 0; i < lines.length; i++) {
          final l = lines[i].trimLeft();
          if (l.startsWith('//')) continue;
          if (_hex.hasMatch(l) || _named.hasMatch(l)) {
            offenders.add('${f.path}:${i + 1}: ${l.trim()}');
          }
        }
      }
    }
    expect(offenders, isEmpty,
        reason: 'Rangni AppPalette dan oling:\n${offenders.join('\n')}');
  });
}
