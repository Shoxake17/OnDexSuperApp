import 'package:chust_restaurant/pages/menu_page.dart' show fiscalCodesError;
import 'package:flutter_test/flutter_test.dart';

// ONDEXECOSY-701: taom formasidagi fiskal kod tekshiruvi server qoidasi
// (`catalog.ValidateFiscalCodes`) bilan bir xil bo'lishi kerak — aks holda
// panel o'tkazgan kodni server rad etadi yoki aksincha.
void main() {
  test('ikkalasi bo\'sh — kassa standarti, xato yo\'q', () {
    expect(fiscalCodesError('', ''), isNull);
  });

  test('to\'g\'ri juftlik qabul qilinadi', () {
    expect(fiscalCodesError('10202001001000001', '1501146'), isNull);
  });

  test('MXIK 17 raqam emas — xato', () {
    expect(fiscalCodesError('123', '1501146'), contains('17'));
    expect(fiscalCodesError('1020200100100000A', '1501146'), contains('17'));
  });

  test('qadoq kodisiz yoki harfli — xato', () {
    expect(fiscalCodesError('10202001001000001', ''), contains('Qadoq'));
    expect(fiscalCodesError('10202001001000001', '15a'), contains('Qadoq'));
    expect(fiscalCodesError('', '1501146'), contains('17'));
  });
}
