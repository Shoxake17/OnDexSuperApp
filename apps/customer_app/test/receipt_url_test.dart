import 'package:flutter_test/flutter_test.dart';
import 'package:chust_customer/screens/tracking_screen.dart' show isReceiptUrl;

// ONDEXECOSY-702: ilova faqat shlyuz/soliq domenidagi https chekni ochadi.
void main() {
  test('shlyuz va soliq cheki qabul qilinadi', () {
    expect(isReceiptUrl('https://checkout.multicard.uz/check/abc'), isTrue);
    expect(isReceiptUrl('https://ofd.soliq.uz/check?t=1'), isTrue);
    expect(isReceiptUrl('https://multicard.uz/c/1'), isTrue);
  });

  test('begona, http, aldovchi domen va login qismli havola rad etiladi', () {
    for (final bad in [
      '',
      'http://checkout.multicard.uz/x',
      'https://evil.example/check',
      'https://multicard.uz.evil.com/x',
      'https://user@checkout.multicard.uz/x',
      'javascript:alert(1)',
    ]) {
      expect(isReceiptUrl(bad), isFalse, reason: bad);
    }
  });
}
