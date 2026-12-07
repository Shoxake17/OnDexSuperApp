import 'package:flutter/material.dart';

import '../api.dart';

/// Feature flag API (AS-1.2, ONDEXECOSY-607). O'zgartirish `guarded` orqali —
/// server sabab va Authenticator kodini so'raydi; har o'zgarish auditda.
extension FlagsApi on AdminApi {
  Future<List<Map<String, dynamic>>> flags() async =>
      _list((await send('GET', '/admin/flags') as Map)['flags']);

  Future<List<Map<String, dynamic>>> flagAudit(String key) async =>
      _list((await send('GET', '/admin/flags/audit?key=${Uri.encodeQueryComponent(key)}&limit=50') as Map)['audit']);

  Future<void> setFlag(String key, Map<String, dynamic> body) =>
      guarded('PUT', '/admin/flags/${Uri.encodeComponent(key)}', body);

  static List<Map<String, dynamic>> _list(Object? v) =>
      [for (final x in (v as List? ?? const [])) Map<String, dynamic>.from(x as Map)];
}

final _keyRe = RegExp(r'^[a-z][a-z0-9_.-]{1,63}$');

List<String> _strs(Object? v) => [for (final x in (v as List? ?? const [])) '$x'];

/// Flag'ni serverga yuboriladigan to'liq ko'rinishga keltiradi (PUT har
/// doim TO'LIQ holat — qisman yuborilsa qolgan maydonlar nolga tushadi).
Map<String, dynamic> _body(Map<String, dynamic> f) => {
      'description': f['description'] ?? '',
      'enabled': f['enabled'] == true,
      'rollout_percent': (f['rollout_percent'] as num?)?.toInt() ?? 0,
      'allow_businesses': _strs(f['allow_businesses']),
      'deny_businesses': _strs(f['deny_businesses']),
      'allow_users': _strs(f['allow_users']),
      'public': f['public'] == true,
    };

/// "Feature flag'lar" — yangi funksiyalarni deploy'siz yoqish/o'chirish.
///
/// Yangi funksiya prod'ga O'CHIQ holda chiqadi. Bu yerda avval ichki
/// biznesga (ruxsat ro'yxati), keyin foizga, keyin hammaga yoqiladi. Muammo
/// bo'lsa — "O'chirish": funksiya ~5 soniyada hamma joyda o'chadi.
class FlagsPage extends StatefulWidget {
  const FlagsPage({super.key});

  @override
  State<FlagsPage> createState() => _FlagsPageState();
}

class _FlagsPageState extends State<FlagsPage> {
  List<Map<String, dynamic>> _flags = [];
  String? _error;
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _run(Future<void> Function() f) async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      await f();
    } on ApiException catch (e) {
      _error = e.statusCode == 404 ? 'Server yangilanmagan (feature flag\'lar yo\'q)' : e.message;
    } catch (e) {
      _error = '$e';
    }
    if (mounted) setState(() => _loading = false);
  }

  Future<void> _load() => _run(() async => _flags = await api.flags());

  Future<void> _save(String key, Map<String, dynamic> body) => _run(() async {
        await api.setFlag(key, body);
        _flags = await api.flags();
      });

  Future<void> _killSwitch(Map<String, dynamic> f) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: Text('"${f['key']}" ni o\'chirish?'),
        content: const Text(
            'Funksiya HAMMA uchun (ruxsat ro\'yxatidagilar ham) ~5 soniyada o\'chadi. '
            'Foiz va ro\'yxatlar saqlanadi — keyin qayta yoqish mumkin.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Bekor')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: Colors.red.shade700),
            onPressed: () => Navigator.pop(c, true),
            child: const Text('O\'chirish'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    await _save(f['key'] as String, {..._body(f), 'enabled': false});
  }

  Future<void> _edit([Map<String, dynamic>? existing]) async {
    final result = await showDialog<(String, Map<String, dynamic>)>(
      context: context,
      builder: (_) => _FlagDialog(existing: existing),
    );
    if (result == null) return;
    await _save(result.$1, result.$2);
  }

  Future<void> _history(String key) async {
    List<Map<String, dynamic>> log = [];
    String? err;
    try {
      log = await api.flagAudit(key);
    } catch (e) {
      err = '$e';
    }
    if (!mounted) return;
    await showDialog<void>(
      context: context,
      builder: (c) => AlertDialog(
        title: Text('Tarix: $key'),
        content: SizedBox(
          width: 560,
          height: 420,
          child: err != null
              ? Text(err, style: const TextStyle(color: Colors.red))
              : log.isEmpty
                  ? const Center(child: Text('Tarix bo\'sh'))
                  : ListView.separated(
                      itemCount: log.length,
                      separatorBuilder: (_, __) => const Divider(height: 1),
                      itemBuilder: (_, i) {
                        final e = log[i];
                        final before = e['before'] as Map?;
                        final after = e['after'] as Map? ?? const {};
                        String state(Map? m) => m == null
                            ? 'yo\'q'
                            : '${m['enabled'] == true ? 'yoqiq' : 'o\'chiq'}, ${m['rollout_percent'] ?? 0}%';
                        return ListTile(
                          dense: true,
                          title: Text('${state(before)}  →  ${state(after)}'),
                          subtitle: Text('${e['reason'] ?? ''}\n${e['actor'] ?? ''} · ${_time(e['at'])}'),
                          isThreeLine: true,
                        );
                      },
                    ),
        ),
        actions: [TextButton(onPressed: () => Navigator.pop(c), child: const Text('Yopish'))],
      ),
    );
  }

  static String _time(Object? v) {
    final t = DateTime.tryParse('${v ?? ''}')?.toLocal();
    if (t == null) return '';
    String two(int n) => n.toString().padLeft(2, '0');
    return '${t.year}-${two(t.month)}-${two(t.day)} ${two(t.hour)}:${two(t.minute)}';
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        title: const Text('Feature flag\'lar'),
        actions: [
          IconButton(
              key: const ValueKey('flags-refresh'),
              tooltip: 'Yangilash',
              onPressed: _loading ? null : _load,
              icon: const Icon(Icons.refresh)),
          const SizedBox(width: 8),
          FilledButton.icon(
            key: const ValueKey('flags-new'),
            onPressed: _loading ? null : () => _edit(),
            icon: const Icon(Icons.add),
            label: const Text('Yangi flag'),
          ),
          const SizedBox(width: 16),
        ],
      ),
      body: Column(children: [
        if (_loading) const LinearProgressIndicator(minHeight: 2),
        if (_error != null)
          MaterialBanner(
            content: Text(_error!),
            backgroundColor: Colors.red.shade50,
            actions: [TextButton(onPressed: _load, child: const Text('Qayta urinish'))],
          ),
        const Padding(
          padding: EdgeInsets.fromLTRB(16, 12, 16, 4),
          child: Text(
            'Yangi funksiya prod\'ga O\'CHIQ holda chiqadi. Avval ruxsat ro\'yxatidagi bizneslarga, '
            'keyin foizga, keyin hammaga yoqing. Muammo bo\'lsa — "O\'chirish": deploy\'siz, ~5 soniyada.',
            style: TextStyle(fontSize: 12.5, color: Colors.black54),
          ),
        ),
        Expanded(
          child: _flags.isEmpty && !_loading && _error == null
              ? const Center(child: Text('Hali flag yo\'q'))
              : ListView.builder(
                  padding: const EdgeInsets.all(12),
                  itemCount: _flags.length,
                  itemBuilder: (_, i) => _FlagCard(
                    flag: _flags[i],
                    busy: _loading,
                    onEdit: () => _edit(_flags[i]),
                    onKill: () => _killSwitch(_flags[i]),
                    onHistory: () => _history(_flags[i]['key'] as String),
                  ),
                ),
        ),
      ]),
    );
  }
}

class _FlagCard extends StatelessWidget {
  const _FlagCard({
    required this.flag,
    required this.busy,
    required this.onEdit,
    required this.onKill,
    required this.onHistory,
  });

  final Map<String, dynamic> flag;
  final bool busy;
  final VoidCallback onEdit, onKill, onHistory;

  @override
  Widget build(BuildContext context) {
    final on = flag['enabled'] == true;
    final pct = (flag['rollout_percent'] as num?)?.toInt() ?? 0;
    final allow = _strs(flag['allow_businesses']).length + _strs(flag['allow_users']).length;
    final deny = _strs(flag['deny_businesses']).length;
    final reach = !on
        ? 'Hech kimga'
        : pct >= 100
            ? 'Hammaga'
            : '$pct% + ruxsat ro\'yxati ($allow)';
    return Card(
      key: ValueKey('flag-${flag['key']}'),
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Icon(on ? Icons.toggle_on : Icons.toggle_off,
              size: 36, color: on ? Colors.green.shade700 : Colors.grey.shade500),
          const SizedBox(width: 12),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Wrap(spacing: 8, crossAxisAlignment: WrapCrossAlignment.center, children: [
                SelectableText('${flag['key']}', style: const TextStyle(fontWeight: FontWeight.w600, fontFamily: 'monospace')),
                if (flag['public'] == true)
                  const Chip(label: Text('ilovalarga ko\'rinadi'), visualDensity: VisualDensity.compact),
                if (deny > 0) Chip(label: Text('taqiq: $deny'), visualDensity: VisualDensity.compact),
              ]),
              if ('${flag['description'] ?? ''}'.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(top: 4),
                  child: Text('${flag['description']}', style: const TextStyle(color: Colors.black87)),
                ),
              const SizedBox(height: 6),
              Text('Kimga yoqiq: $reach',
                  style: TextStyle(color: on ? Colors.green.shade800 : Colors.black54, fontSize: 13)),
              Text('Oxirgi o\'zgarish: ${flag['updated_by'] ?? ''} · ${_FlagsPageState._time(flag['updated_at'])}',
                  style: const TextStyle(color: Colors.black45, fontSize: 12)),
            ]),
          ),
          Wrap(spacing: 6, children: [
            IconButton(tooltip: 'Tarix', onPressed: busy ? null : onHistory, icon: const Icon(Icons.history)),
            OutlinedButton(onPressed: busy ? null : onEdit, child: const Text('Tahrirlash')),
            if (on)
              FilledButton(
                key: ValueKey('flag-kill-${flag['key']}'),
                style: FilledButton.styleFrom(backgroundColor: Colors.red.shade700),
                onPressed: busy ? null : onKill,
                child: const Text('O\'chirish'),
              ),
          ]),
        ]),
      ),
    );
  }
}

/// Yaratish/tahrirlash oynasi. Natija: (kalit, to'liq tana).
class _FlagDialog extends StatefulWidget {
  const _FlagDialog({this.existing});

  final Map<String, dynamic>? existing;

  @override
  State<_FlagDialog> createState() => _FlagDialogState();
}

class _FlagDialogState extends State<_FlagDialog> {
  late final _key = TextEditingController(text: '${widget.existing?['key'] ?? ''}');
  late final _desc = TextEditingController(text: '${widget.existing?['description'] ?? ''}');
  late final _allowBiz = TextEditingController(text: _strs(widget.existing?['allow_businesses']).join('\n'));
  late final _denyBiz = TextEditingController(text: _strs(widget.existing?['deny_businesses']).join('\n'));
  late final _allowUsers = TextEditingController(text: _strs(widget.existing?['allow_users']).join('\n'));
  late bool _enabled = widget.existing?['enabled'] == true;
  late bool _public = widget.existing?['public'] == true;
  late double _pct = ((widget.existing?['rollout_percent'] as num?)?.toDouble() ?? 0).clamp(0, 100);
  String? _err;

  bool get _isNew => widget.existing == null;

  @override
  void dispose() {
    for (final c in [_key, _desc, _allowBiz, _denyBiz, _allowUsers]) {
      c.dispose();
    }
    super.dispose();
  }

  static List<String> _lines(String s) => [
        for (final l in s.split(RegExp(r'[\n,]')))
          if (l.trim().isNotEmpty) l.trim()
      ];

  void _submit() {
    final key = _key.text.trim();
    if (!_keyRe.hasMatch(key)) {
      setState(() => _err = 'Kalit: kichik lotin harfi bilan boshlansin; faqat a-z 0-9 . _ - (2–64 belgi). '
          'Masalan: club.enabled');
      return;
    }
    Navigator.pop(context, (
      key,
      {
        'description': _desc.text.trim(),
        'enabled': _enabled,
        'rollout_percent': _pct.round(),
        'allow_businesses': _lines(_allowBiz.text),
        'deny_businesses': _lines(_denyBiz.text),
        'allow_users': _lines(_allowUsers.text),
        'public': _public,
      }
    ));
  }

  @override
  Widget build(BuildContext context) {
    InputDecoration dec(String label, [String? hint]) =>
        InputDecoration(labelText: label, hintText: hint, border: const OutlineInputBorder());
    return AlertDialog(
      title: Text(_isNew ? 'Yangi flag' : 'Flag: ${widget.existing!['key']}'),
      content: SizedBox(
        width: 540,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            if (_isNew) ...[
              TextField(
                  key: const ValueKey('flag-key'),
                  controller: _key,
                  decoration: dec('Kalit', 'club.enabled')),
              const SizedBox(height: 10),
            ],
            TextField(key: const ValueKey('flag-desc'), controller: _desc, decoration: dec('Tavsif')),
            const SizedBox(height: 6),
            SwitchListTile(
              key: const ValueKey('flag-enabled'),
              contentPadding: EdgeInsets.zero,
              title: const Text('Yoqilgan (bosh o\'chirgich)'),
              subtitle: const Text('O\'chiq bo\'lsa hech kim uchun ishlamaydi — ruxsat ro\'yxatidagilar ham.'),
              value: _enabled,
              onChanged: (v) => setState(() => _enabled = v),
            ),
            Text('Foiz bo\'yicha: ${_pct.round()}%'),
            Slider(
              key: const ValueKey('flag-percent'),
              value: _pct,
              max: 100,
              divisions: 20,
              label: '${_pct.round()}%',
              onChanged: (v) => setState(() => _pct = v),
            ),
            TextField(
                controller: _allowBiz,
                minLines: 1,
                maxLines: 4,
                decoration: dec('Ruxsat: biznes ID\'lari (har qatorda bittadan)', 'foizdan qat\'i nazar yoqiladi')),
            const SizedBox(height: 10),
            TextField(
                controller: _allowUsers,
                minLines: 1,
                maxLines: 3,
                decoration: dec('Ruxsat: foydalanuvchi ID\'lari')),
            const SizedBox(height: 10),
            TextField(
                controller: _denyBiz,
                minLines: 1,
                maxLines: 3,
                decoration: dec('Taqiq: biznes ID\'lari', 'ruxsatdan ham ustun')),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('Ilovalarga ko\'rinadi'),
              subtitle: const Text('Ilovalar /config/flags orqali o\'qiydi. O\'chiq — faqat server ichida.'),
              value: _public,
              onChanged: (v) => setState(() => _public = v),
            ),
            if (_err != null) Text(_err!, style: const TextStyle(color: Colors.red)),
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Bekor')),
        FilledButton(key: const ValueKey('flag-save'), onPressed: _submit, child: const Text('Saqlash')),
      ],
    );
  }
}
