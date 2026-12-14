import 'package:chust_customer/data/quote_service.dart';
import 'package:flutter_test/flutter_test.dart';

/// Aksiya sovg'asi (ONDEXECOSY-690): server savatga o'zi qo'shgan qator
/// alohida ko'rsatiladi va savatdagi shu taom qatori summasini bosib ketmaydi.
void main() {
  final res = <String, dynamic>{
    'total_tiyin': 6000000,
    'lines': [
      {'product_id': 'burger', 'qty': 1, 'total_tiyin': 3000000},
      {'product_id': 'burger', 'qty': 1, 'total_tiyin': 0, 'name': 'Burger', 'gift': true},
      {'product_id': 'cola', 'qty': 1, 'total_tiyin': 3000000},
    ],
  };

  test('sovg\'a qatori savat summalariga aralashmaydi', () {
    final q = parseQuote(res);
    expect(q.lineTotals['burger'], 3000000);
    expect(q.lineTotals['cola'], 3000000);
  });

  test('sovg\'a alohida ro\'yxatda', () {
    final q = parseQuote(res);
    expect(q.gifts, hasLength(1));
    expect(q.gifts.single.name, 'Burger');
    expect(q.gifts.single.qty, 1);
    expect(q.gifts.single.totalTiyin, 0);
  });

  test('sovg\'asiz javob', () {
    expect(parseQuote({'total_tiyin': 100, 'lines': []}).gifts, isEmpty);
  });
}
