import 'package:flutter/material.dart';

import '../theme.dart';

/// Taom qo'shimchalari (ONDEXECOSY-683) — panel muharriri.
///
/// Guruh: nom, min (majburiy tanlov soni, 0 — ixtiyoriy), max; variantlar:
/// nom, qo'shimcha narx (so'm), mavjudlik. Tekshiruvning HAQIQIYSI
/// serverda (`catalog.NormalizeModifiers`) — bu yerda faqat qulaylik.
/// Poster'dan kelgan guruhlar ("pg-" ID) Poster'da boshqariladi: bu yerda
/// o'zgartirilsa keyingi sinxronda qayta yoziladi.

/// Serverdan kelgan JSON'ning chuqur nusxasi (tahrir asl xaritaga tegmasin).
List<Map<String, dynamic>> copyModifierGroups(Object? raw) {
  if (raw is! List) return [];
  return [
    for (final g in raw)
      if (g is Map)
        {
          'id': '${g['id'] ?? ''}',
          'name': '${g['name'] ?? ''}',
          'min': (g['min'] as num?)?.toInt() ?? 0,
          'max': (g['max'] as num?)?.toInt() ?? 1,
          'options': [
            for (final o in (g['options'] as List? ?? const []))
              if (o is Map)
                {
                  'id': '${o['id'] ?? ''}',
                  'name': '${o['name'] ?? ''}',
                  'price_tiyin': (o['price_tiyin'] as num?)?.toInt() ?? 0,
                  'available': o['available'] != false,
                },
          ],
        },
  ];
}

bool isPosterGroup(Map<String, dynamic> g) =>
    '${g['id'] ?? ''}'.startsWith('pg-');

/// Formadagi qisqa ko'rinish + "Tahrirlash" tugmasi.
class ModifiersSummary extends StatelessWidget {
  final List<Map<String, dynamic>> groups;
  final VoidCallback? onEdit;

  const ModifiersSummary({super.key, required this.groups, this.onEdit});

  @override
  Widget build(BuildContext context) {
    final text = groups.isEmpty
        ? 'Qo\'shimcha yo\'q (masalan: sous, pishloq, achchiqlik darajasi)'
        : groups
            .map((g) =>
                '${g['name']} (${(g['options'] as List).length} ta)')
            .join(', ');
    return Row(
      children: [
        Expanded(
          child: Text(text,
              style: TextStyle(
                  color: groups.isEmpty
                      ? OnDexColors.inkFaint
                      : OnDexColors.ink)),
        ),
        const SizedBox(width: 12),
        OutlinedButton.icon(
          key: const Key('modifiers-edit'),
          onPressed: onEdit,
          icon: const Icon(Icons.tune, size: 18),
          label: Text(groups.isEmpty ? 'Qo\'shish' : 'Tahrirlash'),
        ),
      ],
    );
  }
}

/// Muharrir oynasi. Bekor qilinsa `null`.
Future<List<Map<String, dynamic>>?> showModifiersEditor(
        BuildContext context, List<Map<String, dynamic>> groups) =>
    showDialog<List<Map<String, dynamic>>>(
      context: context,
      builder: (_) => _ModifiersDialog(initial: copyModifierGroups(groups)),
    );

class _ModifiersDialog extends StatefulWidget {
  final List<Map<String, dynamic>> initial;
  const _ModifiersDialog({required this.initial});

  @override
  State<_ModifiersDialog> createState() => _ModifiersDialogState();
}

class _ModifiersDialogState extends State<_ModifiersDialog> {
  late final List<Map<String, dynamic>> _groups = widget.initial;
  String? _error;

  List<Map<String, dynamic>> _opts(Map<String, dynamic> g) =>
      (g['options'] as List).cast<Map<String, dynamic>>();

  String? _validate() {
    for (final g in _groups) {
      final name = '${g['name']}'.trim();
      if (name.isEmpty) return 'Guruh nomini kiriting';
      final opts = _opts(g);
      if (opts.isEmpty) return '"$name" guruhiga kamida bitta variant qo\'shing';
      if (opts.any((o) => '${o['name']}'.trim().isEmpty)) {
        return '"$name" guruhida variant nomi bo\'sh';
      }
      final min = g['min'] as int, max = g['max'] as int;
      if (max < 1 || min > max || max > opts.length) {
        return '"$name": tanlov chegarasi noto\'g\'ri (eng ko\'pi variantlar sonidan oshmasin)';
      }
    }
    return null;
  }

  void _save() {
    final err = _validate();
    if (err != null) {
      setState(() => _error = err);
      return;
    }
    for (final g in _groups) {
      g['name'] = '${g['name']}'.trim();
      for (final o in _opts(g)) {
        o['name'] = '${o['name']}'.trim();
      }
    }
    Navigator.of(context).pop(_groups);
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      backgroundColor: OnDexColors.cardBg,
      title: const Text('Qo\'shimchalar'),
      content: SizedBox(
        width: 620,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text(
                'Mijoz taomni savatga qo\'shishda tanlaydi. Narx taom narxiga qo\'shiladi.',
                style: TextStyle(color: OnDexColors.inkDim),
              ),
              for (var i = 0; i < _groups.length; i++) _group(i),
              const SizedBox(height: 12),
              if (_groups.length < 10)
                TextButton.icon(
                  key: const Key('modifiers-add-group'),
                  onPressed: () => setState(() => _groups.add({
                        'id': '',
                        'name': '',
                        'min': 0,
                        'max': 1,
                        'options': <Map<String, dynamic>>[
                          {'id': '', 'name': '', 'price_tiyin': 0, 'available': true},
                        ],
                      })),
                  icon: const Icon(Icons.add),
                  label: const Text('Guruh qo\'shish'),
                ),
              if (_error != null)
                Padding(
                  padding: const EdgeInsets.only(top: 8),
                  child: Text(_error!,
                      style: const TextStyle(color: OnDexColors.danger)),
                ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Bekor qilish')),
        FilledButton(
            key: const Key('modifiers-save'),
            onPressed: _save,
            child: const Text('Saqlash')),
      ],
    );
  }

  Widget _group(int i) {
    final g = _groups[i];
    final opts = _opts(g);
    final poster = isPosterGroup(g);
    return Container(
      // Guruh o'chirilganda maydonlar qo'shnisiga "ko'chib" qolmasin.
      key: ObjectKey(g),
      margin: const EdgeInsets.only(top: 14),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        border: Border.all(color: OnDexColors.cardBorder),
        borderRadius: BorderRadius.circular(12),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (poster)
            const Padding(
              padding: EdgeInsets.only(bottom: 8),
              child: Text(
                'Poster\'dan keladi — o\'zgarishni Poster\'da qiling, aks holda keyingi sinxronda qaytadi.',
                style: TextStyle(color: OnDexColors.warning, fontSize: 12.5),
              ),
            ),
          Row(
            children: [
              Expanded(
                child: TextFormField(
                  initialValue: '${g['name']}',
                  maxLength: 60,
                  decoration: const InputDecoration(
                      labelText: 'Guruh nomi', hintText: 'Masalan: Sous', counterText: ''),
                  onChanged: (v) => g['name'] = v,
                ),
              ),
              const SizedBox(width: 10),
              SizedBox(
                width: 90,
                child: TextFormField(
                  initialValue: '${g['min']}',
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                      labelText: 'Kamida', helperText: '0 — ixtiyoriy'),
                  onChanged: (v) => g['min'] = int.tryParse(v.trim()) ?? 0,
                ),
              ),
              const SizedBox(width: 10),
              SizedBox(
                width: 90,
                child: TextFormField(
                  initialValue: '${g['max']}',
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                      labelText: 'Ko\'pi bilan', helperText: ' '),
                  onChanged: (v) => g['max'] = int.tryParse(v.trim()) ?? 1,
                ),
              ),
              IconButton(
                tooltip: 'Guruhni o\'chirish',
                onPressed: () => setState(() => _groups.removeAt(i)),
                icon: const Icon(Icons.delete_outline, color: OnDexColors.danger),
              ),
            ],
          ),
          for (var j = 0; j < opts.length; j++)
            Row(
              key: ObjectKey(opts[j]),
              children: [
                const SizedBox(width: 12),
                Expanded(
                  child: TextFormField(
                    initialValue: '${opts[j]['name']}',
                    maxLength: 60,
                    decoration: const InputDecoration(
                        labelText: 'Variant', counterText: ''),
                    onChanged: (v) => opts[j]['name'] = v,
                  ),
                ),
                const SizedBox(width: 10),
                SizedBox(
                  width: 130,
                  child: TextFormField(
                    initialValue: '${(opts[j]['price_tiyin'] as int) ~/ 100}',
                    keyboardType: TextInputType.number,
                    decoration: const InputDecoration(
                        labelText: '+ Narx', suffixText: 'so\'m'),
                    onChanged: (v) =>
                        opts[j]['price_tiyin'] = (int.tryParse(v.trim()) ?? 0) * 100,
                  ),
                ),
                Tooltip(
                  message: 'Mavjud',
                  child: Checkbox(
                    value: opts[j]['available'] == true,
                    onChanged: (v) =>
                        setState(() => opts[j]['available'] = v == true),
                  ),
                ),
                IconButton(
                  tooltip: 'Variantni o\'chirish',
                  onPressed: opts.length > 1
                      ? () => setState(() => opts.removeAt(j))
                      : null,
                  icon: const Icon(Icons.close, size: 18),
                ),
              ],
            ),
          if (opts.length < 30)
            TextButton.icon(
              onPressed: () => setState(() => opts.add(
                  {'id': '', 'name': '', 'price_tiyin': 0, 'available': true})),
              icon: const Icon(Icons.add, size: 18),
              label: const Text('Variant qo\'shish'),
            ),
        ],
      ),
    );
  }
}
