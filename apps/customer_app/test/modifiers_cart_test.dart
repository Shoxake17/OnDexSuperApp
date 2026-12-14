import 'package:flutter_test/flutter_test.dart';
import 'package:chust_customer/data/cart_store.dart';
import 'package:chust_customer/data/modifiers.dart';

// ONDEXECOSY-683: qo'shimchali savat qatorlari.
void main() {
  final burger = <String, dynamic>{
    'id': 'b1',
    'price_tiyin': 2000000,
    'modifiers': [
      {
        'id': 'g1', 'name': 'Sous', 'min': 1, 'max': 1,
        'options': [
          {'id': 'o1', 'name': 'Ketchup', 'price_tiyin': 0, 'available': true},
          {'id': 'o2', 'name': 'Pishloqli', 'price_tiyin': 300000, 'available': true},
        ],
      },
      {
        'id': 'g2', 'name': "Qo'shimcha", 'min': 0, 'max': 2,
        'options': [
          {'id': 'o3', 'name': 'Tuxum', 'price_tiyin': 200000, 'available': true},
        ],
      },
    ],
  };

  test('qator kaliti tartibsiz tanlovda bir xil', () {
    final a = CartStore.lineKey('b1', ['o3', 'o2']);
    expect(a, CartStore.lineKey('b1', ['o2', 'o3']));
    expect(CartStore.productIdOf(a), 'b1');
    expect(CartStore.modifiersOf(a), ['o2', 'o3']);
    expect(CartStore.lineKey('b1', const []), 'b1');
    expect(CartStore.modifiersOf('b1'), isEmpty);
  });

  test('narx, nom va majburiy guruh', () {
    expect(hasModifiers(burger), isTrue);
    expect(modifiersPriceTiyin(burger, ['o2', 'o3']), 500000);
    expect(modifiersLabel(burger, ['o3', 'o2']), 'Pishloqli, Tuxum');
    expect(modifiersComplete(burger, {'o3'}), isFalse);
    expect(modifiersComplete(burger, {'o1'}), isTrue);
    expect(hasModifiers({'id': 'x'}), isFalse);
  });
}