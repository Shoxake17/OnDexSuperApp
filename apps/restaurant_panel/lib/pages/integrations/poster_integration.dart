import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../api.dart';

/// Integratsiyalar → Poster (kassa) tafsiloti: ulash, sozlamalar va
/// kassaga yuborilgan buyurtmalar.
///
/// Oqim: token kiritiladi -> server uni Poster'da TEKSHIRADI va shifrlab
/// saqlaydi (token hech qachon qaytarilmaydi, faqat oxirgi 4 belgi) ->
/// "Menyuni import qilish" Poster menyusini OnDex menyusiga ko'chiradi.
/// Poster - manba: narx, nom, turkum va ko'rinish undan olinadi.
///
/// Sarlavha va orqaga tugmasi — markaz sahifasida (`integrations_page.dart`).
/// [onChanged] ulanish holati o'zgarganda markazdagi belgini yangilaydi.
class PosterIntegration extends StatefulWidget {
  const PosterIntegration({super.key, this.onChanged});

  final VoidCallback? onChanged;

  @override
  State<PosterIntegration> createState() => _PosterIntegrationState();
}

class _PosterIntegrationState extends State<PosterIntegration> {
  Map<String, dynamic>? _status;
  List<Map<String, dynamic>> _spots = [];
  List<Map<String, dynamic>> _orders = [];
  String? _error;
  bool _loading = true;
  bool _busy = false;
  bool _disabled = false; // flag o'chiq (404)
  final _token = TextEditingController();
  String _spotId = '';
  Future<List<Map<String, dynamic>>>? _promos;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _token.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final s = await api.posterStatus();
      var orders = <Map<String, dynamic>>[];
      if (s['connected'] == true && s['orders_enabled'] == true) {
        final r = await api.posterOrders();
        orders = ((r['items'] as List?) ?? const [])
            .map((e) => Map<String, dynamic>.from(e as Map))
            .toList();
      }
      if (!mounted) return;
      final was = _status?['connected'] == true;
      setState(() {
        _status = s;
        _orders = orders;
        _spotId = (s['connection'] as Map?)?['spot_id'] as String? ?? '';
      });
      if (was != (s['connected'] == true)) widget.onChanged?.call();
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _disabled = e.statusCode == 404;
        _error = _disabled ? null : e.message;
      });
    } catch (e) {
      if (mounted) setState(() => _error = '$e');
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _connect() async {
    final token = _token.text.trim();
    if (token.isEmpty) {
      _snack('Poster tokenini kiriting');
      return;
    }
    setState(() => _busy = true);
    try {
      final r = await api.posterConnect(token: token, spotId: _spotId);
      _token.clear();
      _spots = ((r['spots'] as List?) ?? const [])
          .map((e) => Map<String, dynamic>.from(e as Map))
          .toList();
      _snack('Poster ulandi');
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  /// Poster ilovasi orqali ulash: ruxsat sahifasi brauzerda ochiladi, natija
  /// OnDex sahifasida ko'rinadi; panelga qaytgach "Yangilash" holatni oladi.
  Future<void> _connectApp() async {
    setState(() => _busy = true);
    try {
      final url = await api.posterOAuthStart();
      final ok = url.isNotEmpty &&
          await launchUrl(Uri.parse(url), mode: LaunchMode.externalApplication);
      _snack(ok
          ? 'Brauzerda Poster ochildi - ruxsat bering, so\'ng "Yangilash"ni bosing'
          : 'Brauzer ochilmadi');
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  bool get _appAvailable => _status?['app_available'] == true;

  Widget _appButton(String label) => OutlinedButton.icon(
        onPressed: _busy ? null : _connectApp,
        icon: const Icon(Icons.bolt_rounded),
        label: Text(label),
      );

  Future<void> _sync() async {
    setState(() => _busy = true);
    try {
      final r = await api.posterSync();
      _snack(
        'Yangilandi: ${r['created'] ?? 0} ta yangi, '
        '${r['updated'] ?? 0} ta yangilandi, '
        '${r['unavailable'] ?? 0} ta mavjud emas qilindi',
      );
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
      await _load();
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _disconnect() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: const Text('Poster ulanishini uzish'),
        content: const Text(
          'Token OnDex\'dan o\'chiriladi. Import qilingan taomlar menyuda qoladi.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(c, false),
            child: const Text('Bekor'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(c, true),
            child: const Text('Uzish'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    setState(() => _busy = true);
    try {
      await api.posterDisconnect();
      _spots = [];
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _setMenuMaster(String master) async {
    setState(() => _busy = true);
    try {
      await api.posterSetMenuMaster(master);
      _snack(master == 'ondex'
          ? 'Menyu endi OnDex\'da boshqariladi - taomlar Poster\'ga o\'zi o\'tadi'
          : 'Menyu endi Poster\'da boshqariladi');
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _setStockSync(bool on, {bool techCards = false}) async {
    setState(() => _busy = true);
    try {
      await api.posterSetStockSync(on, techCards: techCards);
      _snack(on
          ? 'Omborda tugagan tovarlar endi avtomatik "mavjud emas" bo\'ladi'
          : 'Ombor qoldig\'i bo\'yicha yashirish o\'chirildi');
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _setCashByCashier(bool on) async {
    setState(() => _busy = true);
    try {
      await api.posterSetCashByCashier(on);
      _snack(on
          ? 'Naqd buyurtma chekini endi kassir yopadi - fiskal chek kassada chiqadi'
          : 'Naqd buyurtma cheki yetkazilganda OnDex tomonidan yopiladi');
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _setAcceptIn(String mode) async {
    setState(() => _busy = true);
    try {
      await api.posterSetAcceptIn(mode);
      _snack(mode == 'ondex'
          ? 'Endi buyurtmani OnDex panelida qabul qilasiz - Poster\'da chek o\'zi ochiladi'
          : 'Endi buyurtmani Poster kassasida qabul qilasiz');
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _retry(String orderId) async {
    setState(() => _busy = true);
    try {
      await api.posterRetryOrder(orderId);
      _snack('Qayta yuborish navbatga qo\'yildi');
      await _load();
    } on ApiException catch (e) {
      _snack(e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _snack(String m) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(m)));
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (_loading && _status == null)
          const Center(
            child: Padding(
              padding: EdgeInsets.all(32),
              child: CircularProgressIndicator(),
            ),
          )
        else if (_disabled)
          _info(
            Icons.lock_clock_rounded,
            'Kassa integratsiyasi hali siz uchun yoqilmagan. OnDex bilan bog\'laning.',
          )
        else if (_error != null)
          _info(Icons.error_outline_rounded, _error!)
        else ...[
          _posterCard(context),
          if (_status?['connected'] == true &&
              _status?['orders_enabled'] == true) ...[
            const SizedBox(height: 16),
            _ordersCard(Theme.of(context)),
          ],
        ],
      ],
    );
  }

  /// Kassaga yuborilgan buyurtmalar (oxirgi 30 ta).
  /// Ulanishdagi qabul qilish joyi (server standarti - 'poster').
  String get _acceptIn {
    final c = _status?['connection'];
    final v = c is Map ? c['accept_in'] : null;
    return v == 'ondex' ? 'ondex' : 'poster';
  }

  Widget _ordersCard(ThemeData theme) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                const Icon(Icons.receipt_long_rounded),
                const SizedBox(width: 12),
                Expanded(
                  child: Text(
                    'Kassaga yuborilgan buyurtmalar',
                    style: theme.textTheme.titleMedium,
                  ),
                ),
                IconButton(
                  tooltip: 'Yangilash',
                  onPressed: _busy ? null : _load,
                  icon: const Icon(Icons.refresh_rounded),
                ),
              ],
            ),
            const SizedBox(height: 8),
            Text('Buyurtmani qayerda qabul qilasiz?',
                style: theme.textTheme.labelLarge),
            const SizedBox(height: 8),
            SegmentedButton<String>(
              segments: const [
                ButtonSegment(
                  value: 'ondex',
                  icon: Icon(Icons.storefront_rounded),
                  label: Text('OnDex panelida'),
                ),
                ButtonSegment(
                  value: 'poster',
                  icon: Icon(Icons.point_of_sale_rounded),
                  label: Text('Poster kassasida'),
                ),
              ],
              selected: {_acceptIn},
              onSelectionChanged: _busy
                  ? null
                  : (s) {
                      if (s.first != _acceptIn) _setAcceptIn(s.first);
                    },
            ),
            const SizedBox(height: 8),
            Text(
              _acceptIn == 'ondex'
                  ? 'Buyurtmani OnDex panelida qabul qilasiz - shu zahoti Poster\'da tayyor '
                      '(qabul qilingan) chek ochiladi: taomlar, mijoz, manzil va yetkazish narxi bilan. '
                      'Rad etilgan buyurtma Poster\'ga tushmaydi; qabul qilingandan keyin bekor '
                      'bo\'lsa chek Poster\'da o\'chiriladi. Poster\'da "tayyorlanmoqda"/"tayyor" '
                      'qilsangiz OnDex\'da ham o\'zgaradi.'
                  : 'Yetkazish va olib ketish buyurtmalari Poster kassasiga darhol tushadi va '
                      'faqat Poster\'da ishlash kifoya: qabul qilish, "tayyorlanmoqda", "tayyor" va '
                      'chekni yopish OnDex\'da o\'zi yangilanadi (bir necha soniyada). Poster\'da bekor '
                      'qilingan yangi buyurtma OnDex\'da rad etiladi. DIQQAT: bu rejimda OnDex '
                      'panelida qabul qilsangiz, Poster\'dagi buyurtma "yangi" bo\'lib qoladi - '
                      'Poster API uni qabul qila olmaydi.',
              style: theme.textTheme.bodySmall,
            ),
            const SizedBox(height: 8),
            if (_orders.isEmpty)
              const Padding(
                padding: EdgeInsets.symmetric(vertical: 8),
                child: Text('Hali buyurtma yuborilmagan'),
              )
            else
              for (final o in _orders) _orderTile(theme, o),
          ],
        ),
      ),
    );
  }

  Widget _orderTile(ThemeData theme, Map<String, dynamic> o) {
    final state = o['state'] as String? ?? '';
    final ps = (o['poster_status'] as num?)?.toInt() ?? -1;
    final stage = (o['poster_stage'] as num?)?.toInt() ?? 0;
    final check = (o['check_status'] as num?)?.toInt() ?? 0;
    final warn = (o['warning'] as String?) ?? '';
    final err = (o['last_error'] as String?) ?? '';
    final at = DateTime.tryParse(o['created_at'] as String? ?? '')?.toLocal();
    final (String label, IconData icon, bool bad) = switch (state) {
      'sent' when ps == 7 || check == 3 || stage == 70 => (
          'Poster\'da bekor qilindi',
          Icons.cancel_rounded,
          true,
        ),
      'sent' when stage == 50 => ('Yetkazildi', Icons.task_alt_rounded, false),
      'sent' when stage == 40 => (
          'Yo\'lda (kuryer oldi)',
          Icons.delivery_dining_rounded,
          false,
        ),
      'sent' when check == 2 => (
          'Chek yopildi (to\'landi)',
          Icons.paid_rounded,
          false
        ),
      'sent' when stage == 30 => ('Tayyor', Icons.room_service_rounded, false),
      'sent' when stage == 20 => (
          'Tayyorlanmoqda',
          Icons.soup_kitchen_rounded,
          false,
        ),
      'sent' when ps == 1 => (
          'Kassada qabul qilindi',
          Icons.check_circle_rounded,
          false,
        ),
      'sent' => ('Kassaga tushdi', Icons.point_of_sale_rounded, false),
      'sending' => ('Yuborilmoqda…', Icons.schedule_rounded, false),
      'failed' => (
          'Yuborilmadi — qayta urinilmoqda',
          Icons.error_outline_rounded,
          true,
        ),
      'skipped' => ('Yuborilmadi', Icons.block_rounded, true),
      _ => (state, Icons.help_outline_rounded, false),
    };
    final canRetry = state == 'failed' || state == 'skipped';
    final sub = [
      if (at != null) _fmt(at),
      if (err.isNotEmpty) err,
      if (warn.isNotEmpty) warn,
    ].join('\n');
    return ListTile(
      contentPadding: EdgeInsets.zero,
      leading: Icon(icon, color: bad ? theme.colorScheme.error : null),
      title: Text('#${o['order_number'] ?? ''} — $label'),
      subtitle: sub.isEmpty ? null : Text(sub),
      isThreeLine: sub.contains('\n'),
      trailing: canRetry
          ? TextButton(
              onPressed: _busy ? null : () => _retry(o['order_id'] as String),
              child: const Text('Qayta yuborish'),
            )
          : null,
    );
  }

  Widget _info(IconData icon, String text) => Card(
        child: ListTile(leading: Icon(icon), title: Text(text)),
      );

  Widget _posterCard(BuildContext context) {
    final s = _status ?? const {};
    final available = s['available'] == true;
    final connected = s['connected'] == true;
    final c = Map<String, dynamic>.from((s['connection'] as Map?) ?? const {});
    final theme = Theme.of(context);
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (!available)
              const Text(
                'Kassa integratsiyasi OnDex tomonida hali sozlanmagan — OnDex bilan bog\'laning.',
              )
            else if (!connected)
              _connectForm(theme)
            else
              _connectedView(theme, c),
          ],
        ),
      ),
    );
  }

  Widget _connectForm(ThemeData theme) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (_appAvailable) ...[
          const Text(
            'Tavsiya: OnDex ilovasini Poster\'da o\'rnating - token kerak emas, '
            'o\'zgarishlar (cheklar, menyu) soniyalarda keladi.',
          ),
          const SizedBox(height: 8),
          _appButton('Poster ilovasi orqali ulash'),
          const SizedBox(height: 16),
          const Text('Yoki shaxsiy token bilan:'),
          const SizedBox(height: 8),
        ],
        const Text(
          'Poster > Access > Integrations bo\'limidagi "Personal integration" tokenini nusxalab qo\'ying.',
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _token,
          obscureText: true,
          enableSuggestions: false,
          autocorrect: false,
          decoration: const InputDecoration(
            labelText: 'Poster tokeni',
            hintText: '123456:abcdef...',
            border: OutlineInputBorder(),
          ),
          onSubmitted: (_) => _busy ? null : _connect(),
        ),
        if (_spots.length > 1) ...[const SizedBox(height: 12), _spotPicker()],
        const SizedBox(height: 12),
        FilledButton.icon(
          onPressed: _busy ? null : _connect,
          icon: const Icon(Icons.link_rounded),
          label: const Text('Ulash'),
        ),
      ],
    );
  }

  String _hookAt(Map<String, dynamic> c) {
    final at = DateTime.tryParse(c['last_webhook_at'] as String? ?? '')?.toLocal();
    return at == null ? ' - hali voqea kelmagan' : ' - oxirgi voqea ${_fmt(at)}';
  }

  /// Poster kassa faoliyati (ONDEXECOSY-696): smena, moliya, ta'minot, aksiya.
  String _activity(Map<String, dynamic> c) {
    final a = Map<String, dynamic>.from((c['activity'] as Map?) ?? const {});
    const names = {
      'shift': 'smena',
      'finance': 'moliya',
      'supply': 'ta\'minot',
      'promotion': 'aksiya',
      'waste': 'hisobdan chiqarish',
    };
    return [
      for (final e in names.entries)
        if (DateTime.tryParse(a[e.key] as String? ?? '') case final at?)
          '${e.value} ${_fmt(at.toLocal())}',
    ].join(' · ');
  }

  Widget _spotPicker() => DropdownButtonFormField<String>(
        initialValue:
            _spots.any((s) => s['spot_id'] == _spotId) ? _spotId : null,
        decoration: const InputDecoration(
          labelText: 'Filial',
          border: OutlineInputBorder(),
        ),
        items: [
          for (final s in _spots)
            DropdownMenuItem(
              value: s['spot_id'] as String,
              child:
                  Text((s['spot_name'] as String?) ?? s['spot_id'] as String),
            ),
        ],
        onChanged: (v) => setState(() => _spotId = v ?? ''),
      );

  Widget _connectedView(ThemeData theme, Map<String, dynamic> c) {
    final last = Map<String, dynamic>.from(
      (c['last_sync'] as Map?) ?? const {},
    );
    final lastAt =
        DateTime.tryParse(c['last_sync_at'] as String? ?? '')?.toLocal();
    final err = (c['last_error'] as String?) ?? '';
    final every = (_status?['auto_sync_minutes'] as num?)?.toInt() ?? 0;
    final imgErr = (last['image_errors'] as num?)?.toInt() ?? 0;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _row('Akkaunt', c['account'] as String? ?? ''),
        _row(
          'Filial',
          (c['spot_name'] as String?)?.isNotEmpty == true
              ? c['spot_name'] as String
              : c['spot_id'] as String? ?? '',
        ),
        _row('Token', c['token_masked'] as String? ?? ''),
        _row(
          'Real vaqt (webhook)',
          c['app_linked'] == true
              ? 'yoqilgan${_hookAt(c)}'
              : 'o\'chiq - o\'zgarishlar har $every daqiqada keladi',
        ),
        if (_activity(c).isNotEmpty) _row('Kassa faoliyati', _activity(c)),
        ExpansionTile(
          tilePadding: EdgeInsets.zero,
          title: const Text('Poster aksiyalari'),
          subtitle: const Text(
            'Faol aksiyalar OnDex buyurtmalariga ham avtomatik qo\'llanadi '
            '(sovg\'a savatga o\'zi qo\'shiladi). O\'zgartirish - Poster\'da.',
          ),
          onExpansionChanged: (open) {
            if (open && _promos == null) {
              setState(() => _promos = api.posterPromotions());
            }
          },
          children: [
            FutureBuilder<List<Map<String, dynamic>>>(
              future: _promos,
              builder: (context, snap) {
                if (snap.connectionState != ConnectionState.done) {
                  return const Padding(
                    padding: EdgeInsets.all(12),
                    child: CircularProgressIndicator(),
                  );
                }
                if (snap.hasError) {
                  return Text('Yuklanmadi: ${snap.error}');
                }
                final list = snap.data ?? const [];
                if (list.isEmpty) {
                  return const ListTile(title: Text('Poster\'da aksiya yo\'q'));
                }
                return Column(
                  children: [
                    for (final p in list)
                      ListTile(
                        dense: true,
                        leading: Icon(
                          p['active'] == true
                              ? Icons.local_offer_rounded
                              : Icons.history_rounded,
                        ),
                        title: Text(p['name'] as String? ?? ''),
                        subtitle: Text([
                          p['active'] == true ? 'faol' : 'nofaol',
                          if ((p['date_end'] as String? ?? '').isNotEmpty)
                            '${p['date_end']} gacha',
                          if (p['auto_apply'] == true) 'avtomatik',
                        ].join(' · ')),
                      ),
                  ],
                );
              },
            ),
          ],
        ),
        if (c['menu_master'] != 'ondex')
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            value: c['stock_sync'] == true,
            onChanged: _busy ? null : _setStockSync,
            title: const Text('Omborda tugagan tovarni yashirish'),
            subtitle: const Text(
              'Poster omborida qoldig\'i 0 bo\'lgan tovarlar (masalan, ichimliklar) '
              'OnDex\'da "mavjud emas" bo\'ladi, qoldiq kelganda qaytadi. '
              'Tex.karta taomlariga ta\'sir qilmaydi.',
            ),
          ),
        if (c['menu_master'] != 'ondex' && c['stock_sync'] == true)
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            value: c['stock_tech_cards'] == true,
            onChanged: _busy ? null : (v) => _setStockSync(true, techCards: v),
            title: const Text('Ingredienti tugagan taomni ham yashirish'),
            subtitle: const Text(
              'Tex.karta tarkibidagi biror ingredient qoldig\'i 0 yoki minus bo\'lsa '
              'taom OnDex\'da "mavjud emas" bo\'ladi. Faqat Poster\'da ombor '
              'muntazam to\'ldirilsa yoqing - aks holda ko\'p taom yashirinadi.',
            ),
          ),
        SwitchListTile(
          key: const Key('poster-cash-by-cashier'),
          contentPadding: EdgeInsets.zero,
          value: c['cash_by_cashier'] == true,
          onChanged: _busy ? null : _setCashByCashier,
          title: const Text('Naqd chekni kassir yopadi'),
          subtitle: const Text(
            'Naqd buyurtma yetkazilgach chek Poster\'da ochiq qoladi: kassir pulni '
            'qabul qilib terminalda yopadi va fiskal chek kassada chiqadi. '
            'O\'chiq bo\'lsa OnDex chekni naqd to\'lov bilan o\'zi yopadi.',
          ),
        ),
        if (_appAvailable && c['app_linked'] != true) ...[
          const SizedBox(height: 8),
          _appButton('Real vaqtni yoqish (Poster ilovasi)'),
          const SizedBox(height: 8),
        ],
        _row(
          'Avtomatik sinxron',
          every > 0 ? 'yoqilgan — har $every daqiqada' : 'o\'chiq',
        ),
        _row(
          'Oxirgi sinxron',
          lastAt == null
              ? 'hali bo\'lmagan'
              : '${_fmt(lastAt)} — ${last['created'] ?? 0} yangi, '
                  '${last['updated'] ?? 0} yangilangan, '
                  '${last['unchanged'] ?? 0} o\'zgarishsiz, '
                  '${last['unavailable'] ?? 0} mavjud emas'
                  '${imgErr > 0 ? ', $imgErr ta rasm keyinroq yuklanadi' : ''}',
        ),
        if (err.isNotEmpty) ...[
          const SizedBox(height: 8),
          Text(
            'Oxirgi xato: $err',
            style: TextStyle(color: theme.colorScheme.error),
          ),
        ],
        if (((last['unlinked'] as num?) ?? 0) > 0) ...[
          const SizedBox(height: 8),
          Text(
            'Poster\'da yo\'q ${last['unlinked']} ta taom: '
            '${((last['unlinked_names'] as List?) ?? const []).join(', ')}'
            '${((last['unlinked'] as num?) ?? 0) > 20 ? ' va boshqalar' : ''}. '
            'Ularning buyurtmasi Poster chekiga tushmaydi (faqat izohda yoziladi). '
            'Yechim: pastda "OnDex\'da" ni tanlang (taomlar Poster\'ga o\'zi qo\'shiladi), '
            'yoki ularni Poster\'da qo\'shing, ortiqcha nusxasini OnDex\'da o\'chiring.',
            style: TextStyle(color: theme.colorScheme.error),
          ),
        ],
        const SizedBox(height: 16),
        Wrap(
          spacing: 12,
          runSpacing: 12,
          children: [
            FilledButton.icon(
              onPressed: _busy ? null : _sync,
              icon: _busy
                  ? const SizedBox(
                      width: 16,
                      height: 16,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : const Icon(Icons.sync_rounded),
              label: const Text('Hozir yangilash'),
            ),
            OutlinedButton.icon(
              onPressed: _busy ? null : _disconnect,
              icon: const Icon(Icons.link_off_rounded),
              label: const Text('Uzish'),
            ),
          ],
        ),
        const SizedBox(height: 16),
        Text('Menyu qayerda boshqariladi?', style: theme.textTheme.labelLarge),
        const SizedBox(height: 8),
        SegmentedButton<String>(
          segments: const [
            ButtonSegment(
              value: 'ondex',
              icon: Icon(Icons.storefront_rounded),
              label: Text('OnDex\'da'),
            ),
            ButtonSegment(
              value: 'poster',
              icon: Icon(Icons.point_of_sale_rounded),
              label: Text('Poster\'da'),
            ),
          ],
          selected: {_menuMaster(c)},
          onSelectionChanged: _busy
              ? null
              : (s) {
                  if (s.first != _menuMaster(c)) _setMenuMaster(s.first);
                },
        ),
        const SizedBox(height: 8),
        if (_menuMaster(c) == 'ondex') ...[
          if (((last['poster_created'] as num?) ?? 0) > 0 ||
              ((last['poster_updated'] as num?) ?? 0) > 0 ||
              ((last['poster_errors'] as num?) ?? 0) > 0)
            _row(
              'Poster\'ga',
              '${last['poster_created'] ?? 0} yaratildi, '
                  '${last['poster_updated'] ?? 0} yangilandi'
                  '${((last['poster_errors'] as num?) ?? 0) > 0 ? ', ${last['poster_errors']} ta yozilmadi (keyingi sinxronda qayta)' : ''}',
            ),
          if (((last['duplicates'] as num?) ?? 0) > 0)
            Text(
              'OnDex menyusida bir xil nomli ${last['duplicates']} ta taom bor - ular Poster\'ga '
              'yuborilmadi. Ortiqcha nusxani o\'chiring yoki nomini o\'zgartiring.',
              style: TextStyle(color: theme.colorScheme.error),
            ),
          Text(
            'Menyuni OnDex\'da boshqarasiz: yangi taom, narx, nom, turkum va mavjudlik har '
            '$every daqiqada Poster\'ga o\'zi o\'tadi. Poster\'da qilingan o\'zgarish qaytariladi '
            '(OnDex qiymati yoziladi). Poster\'da yangi qo\'shilgan taom OnDex\'ga bir marta '
            'olinadi, keyin uni ham OnDex boshqaradi. Poster\'da hech narsa o\'chirilmaydi - '
            'faqat yashiriladi. Rasmlar Poster\'ga o\'tmaydi.',
            style: theme.textTheme.bodySmall,
          ),
        ] else
          Text(
            'Menyu Poster\'dan avtomatik yangilanib turadi: narx, nom, turkum, rasm va '
            'ko\'rinish Poster\'dan olinadi. Poster\'da yashirilgan yoki o\'chirilgan taom '
            'OnDex\'da "mavjud emas" bo\'ladi. OnDex\'da o\'zingiz qo\'ygan rasmlar saqlanadi. '
            '"Hozir yangilash" — kutmasdan darhol yangilash uchun.',
            style: theme.textTheme.bodySmall,
          ),
      ],
    );
  }

  /// Ulanishdagi menyu manbai (server standarti - 'poster').
  static String _menuMaster(Map<String, dynamic> c) =>
      c['menu_master'] == 'ondex' ? 'ondex' : 'poster';

  Widget _row(String k, String v) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 4),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            SizedBox(width: 140, child: Text(k)),
            Expanded(
              child:
                  Text(v, style: const TextStyle(fontWeight: FontWeight.w600)),
            ),
          ],
        ),
      );

  static String _fmt(DateTime d) {
    String two(int n) => n.toString().padLeft(2, '0');
    return '${two(d.day)}.${two(d.month)}.${d.year} ${two(d.hour)}:${two(d.minute)}';
  }
}
