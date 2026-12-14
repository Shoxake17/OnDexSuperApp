import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:chust_restaurant/widgets/modifiers_editor.dart';

// ONDEXECOSY-683: panel qo'shimchalar muharriri.
void main() {
  test('nusxa asl ma\'lumotga tegmaydi, Poster guruhi aniqlanadi', () {
    final raw = [
      {
        'id': 'pg-29', 'name': 'Sous', 'min': 1, 'max': 1,
        'options': [
          {'id': 'pm-1', 'name': 'Ketchup', 'price_tiyin': 0, 'available': true},
        ],
      },
    ];
    final c = copyModifierGroups(raw);
    (c[0]['options'] as List).clear();
    expect((raw[0]['options'] as List).length, 1);
    expect(isPosterGroup(c[0]), isTrue);
    expect(copyModifierGroups(null), isEmpty);
  });

  testWidgets('guruh qo\'shish va bo\'sh nom rad etiladi', (tester) async {
    List<Map<String, dynamic>>? result;
    await tester.pumpWidget(MaterialApp(
      home: Builder(
        builder: (ctx) => TextButton(
          onPressed: () async => result = await showModifiersEditor(ctx, const []),
          child: const Text('ochish'),
        ),
      ),
    ));
    await tester.tap(find.text('ochish'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('modifiers-add-group')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('modifiers-save')));
    await tester.pumpAndSettle();
    expect(find.text('Guruh nomini kiriting'), findsOneWidget);

    await tester.enterText(find.widgetWithText(TextFormField, 'Guruh nomi'), 'Sous');
    await tester.enterText(find.widgetWithText(TextFormField, 'Variant'), 'Pishloqli');
    await tester.enterText(find.widgetWithText(TextFormField, '+ Narx'), '3000');
    await tester.tap(find.byKey(const Key('modifiers-save')));
    await tester.pumpAndSettle();
    expect(result, isNotNull);
    expect(result!.single['name'], 'Sous');
    final opt = (result!.single['options'] as List).single as Map;
    expect(opt['name'], 'Pishloqli');
    expect(opt['price_tiyin'], 300000);
  });
}
