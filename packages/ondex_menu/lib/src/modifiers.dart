import 'package:flutter/material.dart';
import 'package:ondex_core/ondex_core.dart' show formatSum, AppPalette;
/// Taom qo'shimchalari (ONDEXECOSY-683) — mijoz va affitsiant ilovalari uchun.
///
/// Narx HAR DOIM serverda hisoblanadi: klient faqat variant ID'larini
/// yuboradi. Bu yerdagi hisob — faqat server javobi kelguncha taxmin.

/// Taomning qo'shimcha guruhlari (bo'sh — qo'shimchasiz taom).
List<Map<String, dynamic>> modifierGroups(Map<String, dynamic>? product) {
  final raw = product?['modifiers'];
  if (raw is! List) return const [];
  return [for (final g in raw) if (g is Map) Map<String, dynamic>.from(g)];
}

bool hasModifiers(Map<String, dynamic>? product) =>
    modifierGroups(product).isNotEmpty;

List<Map<String, dynamic>> groupOptions(Map<String, dynamic> group) {
  final raw = group['options'];
  if (raw is! List) return const [];
  return [for (final o in raw) if (o is Map) Map<String, dynamic>.from(o)];
}

/// Tanlangan variantlar — bir dona uchun qo'shimcha narx (taxmin).
int modifiersPriceTiyin(Map<String, dynamic>? product, Iterable<String> ids) {
  final want = ids.toSet();
  if (want.isEmpty) return 0;
  var sum = 0;
  for (final g in modifierGroups(product)) {
    for (final o in groupOptions(g)) {
      if (want.contains(o['id'])) {
        sum += (o['price_tiyin'] as num?)?.toInt() ?? 0;
      }
    }
  }
  return sum;
}

/// Tanlangan variantlar nomlari ("Pishloqli, Tuxum").
String modifiersLabel(Map<String, dynamic>? product, Iterable<String> ids) {
  final want = ids.toSet();
  if (want.isEmpty) return '';
  final names = <String>[];
  for (final g in modifierGroups(product)) {
    for (final o in groupOptions(g)) {
      if (want.contains(o['id'])) names.add('${o['name'] ?? ''}');
    }
  }
  return names.join(', ');
}

/// Majburiy guruhlar (min) bajarilganmi.
bool modifiersComplete(Map<String, dynamic>? product, Set<String> ids) {
  for (final g in modifierGroups(product)) {
    final min = (g['min'] as num?)?.toInt() ?? 0;
    final n = groupOptions(g).where((o) => ids.contains(o['id'])).length;
    if (n < min) return false;
  }
  return true;
}
// ── Savat qatori kaliti ──────────────────────────────────────────────
// Bir taom turli qo'shimchalar bilan alohida qatorlar bo'ladi:
// qo'shimchasiz — mahsulot ID'si, aks holda `ID#variant1,variant2`
// (variantlar tartiblangan — bir xil tanlov = bitta qator).

const _lineSep = '#';

String cartLineKey(String productId, Iterable<String> modifiers) {
  final m = modifiers.where((e) => e.isNotEmpty).toSet().toList()..sort();
  return m.isEmpty ? productId : '$productId$_lineSep${m.join(',')}';
}

String lineProductId(String key) => key.split(_lineSep).first;

List<String> lineModifiers(String key) {
  final i = key.indexOf(_lineSep);
  if (i < 0) return const [];
  return key.substring(i + 1).split(',').where((e) => e.isNotEmpty).toList();
}

/// Serverga yuboriladigan qatorlar (`catalog.ItemRequest`).
List<Map<String, dynamic>> lineRequestItems(Map<String, int> lines) => [
      for (final e in lines.entries)
        if (e.value > 0)
          {
            'product_id': lineProductId(e.key),
            'qty': e.value,
            if (lineModifiers(e.key).isNotEmpty) 'modifiers': lineModifiers(e.key),
          }
    ];

/// Qo'shimcha tanlash oynasi (affitsiant ilovasi). Bekor qilinsa `null`.
Future<List<String>?> showModifierPicker(
        BuildContext context, Map<String, dynamic> product) =>
    showModalBottomSheet<List<String>>(
      context: context,
      isScrollControlled: true,
      useSafeArea: true,
      builder: (_) => _ModifierPicker(product: product),
    );

class _ModifierPicker extends StatefulWidget {
  final Map<String, dynamic> product;
  const _ModifierPicker({required this.product});

  @override
  State<_ModifierPicker> createState() => _ModifierPickerState();
}

class _ModifierPickerState extends State<_ModifierPicker> {
  final Set<String> _sel = {};

  void _toggle(Map<String, dynamic> g, String id) {
    final max = (g['max'] as num?)?.toInt() ?? 1;
    final ids = groupOptions(g).map((o) => '${o['id']}').toSet();
    setState(() {
      if (_sel.remove(id)) return;
      final chosen = _sel.where(ids.contains).toList();
      if (max == 1) {
        _sel.removeAll(chosen);
      } else if (chosen.length >= max) {
        return;
      }
      _sel.add(id);
    });
  }

  @override
  Widget build(BuildContext context) {
    final p = widget.product;
    final price = ((p['price_tiyin'] as num?)?.toInt() ?? 0) +
        modifiersPriceTiyin(p, _sel);
    final ok = modifiersComplete(p, _sel);
    return Padding(
      padding: const EdgeInsets.fromLTRB(20, 16, 20, 16),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('${p['name'] ?? ''}',
              style: const TextStyle(fontSize: 18, fontWeight: FontWeight.bold)),
          Flexible(
            child: SingleChildScrollView(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  for (final g in modifierGroups(p)) ...[
                    const SizedBox(height: 14),
                    Text(
                      '${g['name'] ?? ''}'
                      '${((g['min'] as num?)?.toInt() ?? 0) > 0 ? ' · majburiy' : ''}',
                      style: const TextStyle(fontWeight: FontWeight.w600),
                    ),
                    for (final o in groupOptions(g))
                      CheckboxListTile(
                        key: ValueKey('mod-${o['id']}'),
                        dense: true,
                        contentPadding: EdgeInsets.zero,
                        controlAffinity: ListTileControlAffinity.leading,
                        value: _sel.contains(o['id']),
                        onChanged: o['available'] == false
                            ? null
                            : (_) => _toggle(g, '${o['id']}'),
                        title: Text('${o['name'] ?? ''}'),
                        secondary: ((o['price_tiyin'] as num?)?.toInt() ?? 0) > 0
                            ? Text('+${formatSum((o['price_tiyin'] as num).toInt())}',
                                style: const TextStyle(color: AppPalette.textMuted))
                            : null,
                      ),
                  ],
                ],
              ),
            ),
          ),
          const SizedBox(height: 12),
          SizedBox(
            width: double.infinity,
            height: 50,
            child: FilledButton(
              key: const ValueKey('mod-confirm'),
              onPressed: ok ? () => Navigator.of(context).pop(_sel.toList()) : null,
              child: Text('Qo\'shish · ${formatSum(price)}'),
            ),
          ),
        ],
      ),
    );
  }
}