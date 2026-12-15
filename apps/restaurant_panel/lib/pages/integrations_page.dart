import 'package:flutter/material.dart';

import '../api.dart';
import '../theme.dart';
import '../widgets/page_header.dart';
import 'finance_page.dart' show FinancePage;
import 'integrations/poster_integration.dart';
import 'integrations/rahmat_connect.dart';

/// "Integratsiyalar" — restoran ulagan BARCHA tashqi xizmatlar bitta
/// joyda (ONDEXECOSY-699, `image/integratsiya.png` bo'yicha).
///
/// ┌─ QOIDA ───────────────────────────────────────────────────────────┐
/// Har bir tashqi xizmat (kassa, to'lov shlyuzi, to'lov ilovalari) FAQAT
/// shu yerda ulanadi, uziladi va sozlanadi. "Restoran sozlamalari" va
/// "Moliya" da ular faqat havola sifatida ko'rinadi — bitta narsa ikki
/// joyda yoqib-o'chirilsa, egasi qaysi biri to'g'riligini bilmay qoladi.
///
/// Kartadagi holat FAQAT serverdan: "Ulangan" yozuvi haqiqiy ulanishni
/// bildiradi. Hali qurilmagan xizmat "Tez orada" bilan, bosilmaydi.
///
/// Yangi xizmat qo'shish: [_IntegrationsPageState._items] ga bitta
/// yozuv va [_IntegrationsPageState._detail] ga tafsilot.
/// └───────────────────────────────────────────────────────────────────┘
class IntegrationsPage extends StatefulWidget {
  const IntegrationsPage({super.key, this.onOpenFinance});

  /// Rahmat tafsilotidagi "Tushumlarni ko'rish" — Moliya bo'limiga.
  final VoidCallback? onOpenFinance;

  @override
  State<IntegrationsPage> createState() => _IntegrationsPageState();
}

/// Kartadagi holat belgisi. `attention` — ulangan, lekin ishlashi uchun
/// yana bir sozlama kerak (masalan kassada fiskal chek kodlari yo'q).
enum IntegrationState { connected, attention, notConnected, soon }

class _Integration {
  const _Integration({
    required this.id,
    required this.name,
    required this.description,
    required this.logo,
    required this.state,
  });

  final String id;
  final String name;
  final String description;
  final Widget logo;
  final IntegrationState state;
}

/// To'lov usuli kaliti (`payment_methods`) va ko'rinadigan nomi.
const _payMethods = {
  'payme': 'Payme',
  'click': 'Click',
  'uzum': 'Uzum',
};

class _IntegrationsPageState extends State<IntegrationsPage> {
  Map<String, dynamic>? _settings;
  Map<String, dynamic>? _poster;
  bool _loading = true;
  bool _busy = false;
  String? _error;

  /// Ochiq tafsilot (`null` — kartalar ro'yxati).
  String? _openId;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load({bool quiet = false}) async {
    if (!quiet) {
      setState(() {
        _loading = _settings == null;
        _error = null;
      });
    }
    try {
      final results = await Future.wait([
        api.restaurantSettings(),
        // Kassa integratsiyasi yoqilmagan restoranda 404 — bu xato emas.
        api.posterStatus().then<Map<String, dynamic>?>((v) => v,
            onError: (Object _) => null),
      ]);
      if (!mounted) return;
      setState(() {
        _settings = results[0];
        _poster = results[1];
        _loading = false;
        _error = null;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = e.message;
      });
    } catch (_) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = 'Ma\'lumotni yuklab bo\'lmadi. Internet aloqasini tekshiring.';
      });
    }
  }

  void _toast(String m) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text(m)));
  }

  Map<String, dynamic> get _pm => Map<String, dynamic>.from(
      (_settings?['payment_methods'] as Map?) ?? const {});

  bool get _rahmatConnected =>
      ((_settings?['multicard_store_id'] as String?) ?? '').isNotEmpty;

  /// Onlayn usulni YOQISH mumkinmi (server ham tekshiradi).
  bool get _onlineAvailable => _settings?['online_payments_available'] == true;

  /// Kassada fiskal chek kodlari bor (ONDEXECOSY-703). Busiz yoqilgan
  /// onlayn usullar mijozga ko'rinmaydi.
  bool get _fiscalReady => _settings?['fiscal_ready'] == true;

  /// Rahmat: ulangan + fiskal tayyor = ishlaydi; fiskalsiz — sozlash kerak.
  IntegrationState get _rahmatState => !_rahmatConnected
      ? IntegrationState.notConnected
      : _fiscalReady
          ? IntegrationState.connected
          : IntegrationState.attention;

  /// Bitta to'lov usulini yoqadi/o'chiradi. Server butun `payment_methods`
  /// ni kutadi — qolganlari joriy qiymati bilan yuboriladi.
  Future<void> _setMethod(String key, bool on) async {
    final pm = _pm;
    bool v(String k) => k == key ? on : pm[k] == true;
    setState(() => _busy = true);
    try {
      final json = await api.updateRestaurantSettings({
        'payment_methods': {
          'cash': v('cash'),
          'card_terminal': v('card_terminal'),
          'card_online': v('card_online'),
          'payme': v('payme'),
          'click': v('click'),
          'uzum': v('uzum'),
          // Platforma qoidasi — doim yoqilgan (server `false` ni rad etadi).
          'ondex_wallet': true,
        },
      });
      if (!mounted) return;
      setState(() => _settings = json);
      _toast(on ? 'Yoqildi — mijozlar endi bu usulni ko\'radi' : 'O\'chirildi');
    } on ApiException catch (e) {
      _toast(e.message);
    } catch (_) {
      _toast('Saqlab bo\'lmadi. Internet aloqasini tekshiring.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  List<_Integration> _items() {
    final pm = _pm;
    IntegrationState pay(String k) => pm[k] != true || !_rahmatConnected
        ? IntegrationState.notConnected
        : _fiscalReady
            ? IntegrationState.connected
            : IntegrationState.attention;
    return [
      _Integration(
        id: 'poster',
        name: 'Poster',
        description: 'Kassa tizimi: menyu, buyurtmalar va cheklar avtomatik.',
        logo: const _IconLogo(
            icon: Icons.point_of_sale_rounded,
            color: OnDexColors.primary,
            bg: OnDexColors.primaryTint),
        state: _poster?['connected'] == true
            ? IntegrationState.connected
            : IntegrationState.notConnected,
      ),
      _Integration(
        id: 'rahmat',
        name: 'Rahmat (Multicard)',
        description:
            'Onlayn to\'lov hisobi: pul to\'g\'ridan-to\'g\'ri restoran hisobiga.',
        logo: const _IconLogo(
            icon: Icons.account_balance_rounded,
            color: OnDexColors.teal,
            bg: OnDexColors.tealBg),
        state: _rahmatState,
      ),
      for (final e in _payMethods.entries)
        _Integration(
          id: e.key,
          name: e.value,
          description:
              '${e.value} ilovasi orqali to\'lov qabul qiling.',
          logo: _AssetLogo('assets/payments/${e.key}.png'),
          state: pay(e.key),
        ),
      const _Integration(
        id: 'octo',
        name: 'Octo',
        description: 'Karta orqali onlayn to\'lov — o\'z hisobingiz bilan.',
        logo: _IconLogo(
            icon: Icons.credit_card_rounded,
            color: OnDexColors.purple,
            bg: OnDexColors.purpleBg),
        state: IntegrationState.soon,
      ),
    ];
  }

  @override
  Widget build(BuildContext context) {
    final open = _openId == null
        ? null
        : _items().where((i) => i.id == _openId).firstOrNull;
    return Stack(
      children: [
        SingleChildScrollView(
          padding: kPagePadding,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (open == null) ...[
                const PageHeader(
                  title: 'Integratsiyalar',
                  subtitle:
                      'Kassa va to\'lov xizmatlarini ulang, holatini kuzating',
                ),
                const SizedBox(height: 20),
                if (_loading)
                  const SizedBox(
                      height: 220,
                      child: Center(child: CircularProgressIndicator()))
                else if (_error != null && _settings == null)
                  ErrorText(message: _error!, onRetry: _load)
                else
                  _grid(),
              ] else
                _detailView(open),
            ],
          ),
        ),
        if (_busy)
          const Positioned(
            top: 0,
            left: 0,
            right: 0,
            child: LinearProgressIndicator(minHeight: 2),
          ),
      ],
    );
  }

  Widget _grid() {
    final items = _items();
    return LayoutBuilder(builder: (context, box) {
      const gap = 14.0;
      final columns = box.maxWidth >= 900 ? 2 : 1;
      final width =
          ((box.maxWidth - gap * (columns - 1)) / columns).floorToDouble();
      return Wrap(
        spacing: gap,
        runSpacing: gap,
        children: [
          for (final i in items)
            SizedBox(
              width: width,
              child: IntegrationTile(
                key: ValueKey('integration-${i.id}'),
                name: i.name,
                description: i.description,
                logo: i.logo,
                state: i.state,
                onTap: i.state == IntegrationState.soon
                    ? null
                    : () => setState(() => _openId = i.id),
              ),
            ),
        ],
      );
    });
  }

  Widget _detailView(_Integration i) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(
            key: const ValueKey('integrations-back'),
            onPressed: () {
              setState(() => _openId = null);
              _load(quiet: true);
            },
            icon: const Icon(Icons.arrow_back_rounded, size: 18),
            label: const Text('Integratsiyalar'),
          ),
        ),
        const SizedBox(height: 8),
        _DetailHeader(item: i),
        const SizedBox(height: 16),
        _detail(i.id),
      ],
    );
  }

  Widget _detail(String id) {
    switch (id) {
      case 'poster':
        return PosterIntegration(onChanged: () => _load(quiet: true));
      case 'rahmat':
        return _RahmatDetail(
          settings: _settings ?? const {},
          busy: _busy,
          onChanged: () => _load(quiet: true),
          onCardOnline: (v) => _setMethod('card_online', v),
          onOpenFinance: widget.onOpenFinance,
        );
      default:
        final name = _payMethods[id];
        if (name == null) return const SizedBox.shrink();
        return _PayMethodDetail(
          name: name,
          enabled: _pm[id] == true,
          rahmatConnected: _rahmatConnected,
          fiscalReady: _fiscalReady,
          canEnable: _onlineAvailable,
          busy: _busy,
          onChanged: (v) => _setMethod(id, v),
          onOpenRahmat: () => setState(() => _openId = 'rahmat'),
        );
    }
  }
}

// ─── Karta ─────────────────────────────────────────────────────────────

/// Integratsiya kartasi: logo, nom, tavsif, holat va "›".
class IntegrationTile extends StatelessWidget {
  const IntegrationTile({
    super.key,
    required this.name,
    required this.description,
    required this.logo,
    required this.state,
    this.onTap,
  });

  final String name;
  final String description;
  final Widget logo;
  final IntegrationState state;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: OnDexColors.cardBg,
      borderRadius: BorderRadius.circular(16),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(16),
        child: Container(
          constraints: const BoxConstraints(minHeight: 112),
          padding: const EdgeInsets.fromLTRB(18, 18, 14, 18),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(16),
            border: Border.all(color: OnDexColors.cardBorder),
          ),
          child: Row(
            children: [
              Opacity(
                opacity: state == IntegrationState.soon ? 0.55 : 1,
                child: logo,
              ),
              const SizedBox(width: 18),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Expanded(
                          child: Text(name,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: const TextStyle(
                                  fontSize: 17,
                                  fontWeight: FontWeight.w800,
                                  color: OnDexColors.ink)),
                        ),
                        const SizedBox(width: 8),
                        IntegrationStatusChip(state: state),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Text(description,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(
                            fontSize: 13.5,
                            height: 1.4,
                            color: OnDexColors.inkDim)),
                  ],
                ),
              ),
              const SizedBox(width: 10),
              Container(
                width: 32,
                height: 32,
                decoration: const BoxDecoration(
                    color: OnDexColors.pageBg, shape: BoxShape.circle),
                child: Icon(Icons.chevron_right_rounded,
                    size: 20,
                    color: onTap == null
                        ? OnDexColors.cardBorder
                        : OnDexColors.inkDim),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// "Ulangan" / "Ulanmagan" / "Tez orada".
class IntegrationStatusChip extends StatelessWidget {
  const IntegrationStatusChip({super.key, required this.state});

  final IntegrationState state;

  @override
  Widget build(BuildContext context) {
    final (String label, Color fg, Color bg, IconData? icon) = switch (state) {
      IntegrationState.connected => (
          'Ulangan',
          OnDexColors.success,
          OnDexColors.successBg,
          Icons.check_circle_rounded
        ),
      IntegrationState.attention => (
          'Sozlash kerak',
          OnDexColors.warning,
          OnDexColors.warningBg,
          Icons.error_outline_rounded
        ),
      IntegrationState.notConnected => (
          'Ulanmagan',
          OnDexColors.inkDim,
          OnDexColors.pageBg,
          null
        ),
      IntegrationState.soon => (
          'Tez orada',
          OnDexColors.amber,
          OnDexColors.amberBg,
          Icons.schedule_rounded
        ),
    };
    return Container(
      padding: const EdgeInsets.fromLTRB(8, 4, 10, 4),
      decoration: BoxDecoration(
          color: bg, borderRadius: BorderRadius.circular(999)),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (icon != null)
            Icon(icon, size: 15, color: fg)
          else
            Container(
              width: 8,
              height: 8,
              margin: const EdgeInsets.symmetric(horizontal: 3),
              decoration:
                  BoxDecoration(color: fg, shape: BoxShape.circle),
            ),
          const SizedBox(width: 5),
          Text(label,
              style: TextStyle(
                  fontSize: 12.5, fontWeight: FontWeight.w700, color: fg)),
        ],
      ),
    );
  }
}

class _IconLogo extends StatelessWidget {
  const _IconLogo({required this.icon, required this.color, required this.bg});

  final IconData icon;
  final Color color;
  final Color bg;

  @override
  Widget build(BuildContext context) => Container(
        width: 72,
        height: 72,
        decoration:
            BoxDecoration(color: bg, borderRadius: BorderRadius.circular(16)),
        child: Icon(icon, size: 34, color: color),
      );
}

/// Brend logotipi — haqiqiy rasm (mijoz ilovasidagi fayl).
class _AssetLogo extends StatelessWidget {
  const _AssetLogo(this.asset);

  final String asset;

  @override
  Widget build(BuildContext context) => Container(
        width: 72,
        height: 72,
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(16),
          border: Border.all(color: OnDexColors.cardBorder),
        ),
        child: Image.asset(asset, fit: BoxFit.contain),
      );
}

/// Xato matni va "Qayta urinish".
class ErrorText extends StatelessWidget {
  const ErrorText({super.key, required this.message, required this.onRetry});

  final String message;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 40),
        child: Column(
          children: [
            const Icon(Icons.cloud_off_rounded,
                size: 40, color: OnDexColors.inkFaint),
            const SizedBox(height: 10),
            Text(message,
                textAlign: TextAlign.center,
                style: const TextStyle(fontSize: 14, color: OnDexColors.ink)),
            const SizedBox(height: 14),
            FilledButton(
                onPressed: onRetry, child: const Text('Qayta urinish')),
          ],
        ),
      );
}

// ─── Tafsilot ──────────────────────────────────────────────────────────

class _DetailHeader extends StatelessWidget {
  const _DetailHeader({required this.item});

  final _Integration item;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        item.logo,
        const SizedBox(width: 16),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Wrap(
                spacing: 12,
                runSpacing: 6,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(item.name,
                      style: const TextStyle(
                          fontSize: 24,
                          fontWeight: FontWeight.w800,
                          color: OnDexColors.ink)),
                  IntegrationStatusChip(state: item.state),
                ],
              ),
              const SizedBox(height: 4),
              Text(item.description,
                  style: const TextStyle(
                      fontSize: 14, color: OnDexColors.inkDim)),
            ],
          ),
        ),
      ],
    );
  }
}

/// Tafsilot kartasi (oq fon, chegara).
class _Panel extends StatelessWidget {
  const _Panel({required this.child});

  final Widget child;

  // `Material` (Container rangi EMAS): ichidagi SwitchListTile bosilish
  // effektini shu yuzaga chizadi — rangli quti uni yashirib qo'yardi.
  @override
  Widget build(BuildContext context) => Material(
        color: OnDexColors.cardBg,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(16),
          side: const BorderSide(color: OnDexColors.cardBorder),
        ),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(22, 20, 22, 22),
          child: child,
        ),
      );
}

Widget _infoRow(String k, String v) => Padding(
      padding: const EdgeInsets.symmetric(vertical: 5),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 150,
            child: Text(k,
                style:
                    const TextStyle(fontSize: 13, color: OnDexColors.inkDim)),
          ),
          Expanded(
            child: Text(v,
                style: const TextStyle(
                    fontSize: 13.5,
                    fontWeight: FontWeight.w700,
                    color: OnDexColors.ink)),
          ),
        ],
      ),
    );

/// Rahmat (Multicard): ulanish ma'lumoti, kalitlar, uzish va onlayn karta.
///
/// Rekvizitlar (kassa nomi, hisob raqami) shlyuzdan keladi — bu tashqi
/// so'rov, shuning uchun faqat tafsilot ochilganda yuklanadi.
class _RahmatDetail extends StatefulWidget {
  const _RahmatDetail({
    required this.settings,
    required this.busy,
    required this.onChanged,
    required this.onCardOnline,
    this.onOpenFinance,
  });

  final Map<String, dynamic> settings;
  final bool busy;
  final VoidCallback onChanged;
  final ValueChanged<bool> onCardOnline;
  final VoidCallback? onOpenFinance;

  @override
  State<_RahmatDetail> createState() => _RahmatDetailState();
}

class _RahmatDetailState extends State<_RahmatDetail> {
  Map<String, dynamic>? _finance;
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() => _loading = true);
    try {
      final now = DateTime.now();
      final today = DateTime(now.year, now.month, now.day);
      final j = await api.finance(from: today, to: today);
      if (mounted) setState(() => _finance = j);
    } catch (_) {
      // Shlyuz javob bermasa ham sahifa ishlaydi: sozlamalardagi kassa
      // raqami ko'rsatiladi, kalitlarni o'zgartirish mumkin.
      if (mounted) setState(() => _finance = null);
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  void _changed() {
    FinancePage.forgetConnection();
    widget.onChanged();
    _load();
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.settings;
    final f = _finance;
    final storeId = (s['multicard_store_id'] as String?) ?? '';
    final appId = (s['multicard_app_id'] as String?) ?? '';
    final connected = storeId.isNotEmpty;
    // `available` faqat shlyuz javobidan ma'lum; javob bo'lmasa — bor deb.
    final available = f == null || f['available'] == true;
    final own = f == null ? appId.isNotEmpty : f['own_credentials'] == true;
    String fs(String k) => (f?[k] as String?) ?? '';
    final pm = (s['payment_methods'] as Map?) ?? const {};
    final cardOnline = pm['card_online'] == true;

    if (!connected) {
      return _Panel(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (_loading)
              const LinearProgressIndicator(minHeight: 2)
            else if (!available)
              const RahmatWarning(
                'To\'lov tizimiga ulanish OnDex tomonida hali sozlanmagan. '
                'Kalitlarni kiritish hozir foyda bermaydi — OnDex bilan '
                'bog\'laning.',
              )
            else ...[
              const Text('Ulash uchun nima kerak:',
                  style: TextStyle(
                      fontSize: 13.5,
                      fontWeight: FontWeight.w700,
                      color: OnDexColors.ink)),
              const SizedBox(height: 8),
              const RahmatStep(
                  1,
                  'Multicard (Rahmat) bilan shartnoma tuzing — hisob '
                  'raqamingiz va tashkilot rekvizitlaringiz bo\'yicha.'),
              const RahmatStep(
                  2,
                  'Ular sizga `application_id`, `secret` va kassa raqamini '
                  'beradi.'),
              const RahmatStep(
                  3,
                  'Shu uchtasini kiriting. OnDex ularni tekshirib, pul qaysi '
                  'hisobga tushishini ko\'rsatadi.'),
              const SizedBox(height: 8),
              const Text(
                'Ulangach Payme, Click, Uzum va onlayn karta to\'lovlarini '
                'yoqish mumkin bo\'ladi.',
                style: TextStyle(fontSize: 13, color: OnDexColors.inkDim),
              ),
              const SizedBox(height: 16),
              FilledButton.icon(
                key: const ValueKey('rahmat-connect'),
                onPressed: () => showRahmatConnectDialog(context,
                    appId: '', storeId: '', onSaved: _changed),
                icon: const Icon(Icons.add_link_rounded, size: 19),
                label: const Text('Hisobni ulash'),
              ),
            ],
          ],
        ),
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Panel(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text('Ulanish',
                  style: TextStyle(
                      fontSize: 16,
                      fontWeight: FontWeight.w800,
                      color: OnDexColors.ink)),
              const SizedBox(height: 10),
              if (_loading) const LinearProgressIndicator(minHeight: 2),
              _infoRow(
                  'Kassa',
                  fs('store_title').isEmpty
                      ? '№$storeId'
                      : '${fs('store_title')} (№$storeId)'),
              if (fs('account_masked').isNotEmpty)
                _infoRow('Hisob raqami', fs('account_masked')),
              _infoRow(
                  'Shartnoma',
                  own
                      ? 'o\'z shartnomangiz ($appId) — pul to\'g\'ridan-to\'g\'ri '
                          'sizning hisobingizga tushadi'
                      : 'OnDex shartnomasi ostida'),
              const SizedBox(height: 14),
              Wrap(
                spacing: 10,
                runSpacing: 8,
                children: [
                  OutlinedButton.icon(
                    key: const ValueKey('rahmat-edit'),
                    onPressed: () => showRahmatConnectDialog(context,
                        appId: appId, storeId: storeId, onSaved: _changed),
                    icon: const Icon(Icons.edit_outlined, size: 17),
                    label: const Text('Kalitlarni o\'zgartirish'),
                  ),
                  if (widget.onOpenFinance != null)
                    OutlinedButton.icon(
                      onPressed: widget.onOpenFinance,
                      icon: const Icon(Icons.account_balance_wallet_outlined,
                          size: 17),
                      label: const Text('Tushumlarni ko\'rish'),
                    ),
                  if (own)
                    TextButton.icon(
                      key: const ValueKey('rahmat-disconnect'),
                      onPressed: () =>
                          confirmRahmatDisconnect(context, onDone: _changed),
                      icon: const Icon(Icons.link_off_rounded, size: 17),
                      label: const Text('Uzish'),
                      style: TextButton.styleFrom(
                          foregroundColor: OnDexColors.danger),
                    ),
                ],
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        _FiscalPanel(
          // Moliya javobi yangiroq (server kassadan qayta o'qiydi); u yo'q
          // bo'lsa — sozlamalardagi qiymat.
          ready: f == null ? s['fiscal_ready'] == true : f['fiscal_ready'] == true,
          mxik: fs('fiscal_mxik'),
          packageCode: fs('fiscal_package_code'),
          loading: _loading,
          onRecheck: _changed,
        ),
        const SizedBox(height: 14),
        _Panel(
          child: SwitchListTile(
            key: const ValueKey('rahmat-card-online'),
            contentPadding: EdgeInsets.zero,
            value: cardOnline,
            activeTrackColor: OnDexColors.success,
            onChanged: widget.busy ? null : widget.onCardOnline,
            title: const Text('Onlayn karta (Uzcard, Humo)',
                style: TextStyle(
                    fontSize: 14.5,
                    fontWeight: FontWeight.w700,
                    color: OnDexColors.ink)),
            subtitle: const Text(
                'Mijoz buyurtmani karta bilan oldindan to\'laydi. Payme, Click '
                'va Uzum — alohida kartalarda yoqiladi.',
                style: TextStyle(fontSize: 12.5, color: OnDexColors.inkDim)),
          ),
        ),
      ],
    );
  }
}

/// Fiskal chek holati (ONDEXECOSY-703): kassada MXIK va qadoq kodi bormi.
/// Ular Multicard kabinetida kassa sozlamasiga kiritiladi; OnDex ularni
/// o'qiydi. Yo'q bo'lsa onlayn to'lov mijozga ko'rsatilmaydi.
class _FiscalPanel extends StatelessWidget {
  const _FiscalPanel({
    required this.ready,
    required this.mxik,
    required this.packageCode,
    required this.loading,
    required this.onRecheck,
  });

  final bool ready;
  final String mxik;
  final String packageCode;
  final bool loading;
  final VoidCallback onRecheck;

  @override
  Widget build(BuildContext context) => _Panel(
        child: Column(
          key: const ValueKey('rahmat-fiscal'),
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                const Expanded(
                  child: Text('Fiskal chek',
                      style: TextStyle(
                          fontSize: 16,
                          fontWeight: FontWeight.w800,
                          color: OnDexColors.ink)),
                ),
                IntegrationStatusChip(
                    state: ready
                        ? IntegrationState.connected
                        : IntegrationState.attention),
              ],
            ),
            const SizedBox(height: 10),
            if (ready) ...[
              if (mxik.isNotEmpty) _infoRow('Standart MXIK', mxik),
              if (packageCode.isNotEmpty) _infoRow('Qadoq kodi', packageCode),
              const SizedBox(height: 6),
              const Text(
                'Har onlayn to\'lovga soliq cheki avtomatik chiqadi va mijozga '
                'ko\'rsatiladi. Taomga o\'z MXIK kodini Menyu bo\'limida, taom '
                'formasida kiritish mumkin — kiritilmasa shu standart kod '
                'ishlatiladi.',
                style: TextStyle(fontSize: 12.5, color: OnDexColors.inkDim),
              ),
            ] else ...[
              const RahmatWarning(
                'Kassada fiskal chek kodlari (MXIK va qadoq kodi) kiritilmagan. '
                'Ularsiz onlayn to\'lov yaratilmaydi, shuning uchun mijozlar '
                'Payme, Click, Uzum va kartani ko\'rmaydi.',
              ),
              const SizedBox(height: 8),
              const RahmatStep(1,
                  'Multicard kabinetida kassangizga virtual kassa ulang.'),
              const RahmatStep(2,
                  'Kassa sozlamasida standart MXIK (tasnif.soliq.uz) va qadoq '
                  'kodini kiriting.'),
              const RahmatStep(3, '"Qayta tekshirish" ni bosing.'),
              const SizedBox(height: 10),
              OutlinedButton.icon(
                key: const ValueKey('fiscal-recheck'),
                onPressed: loading ? null : onRecheck,
                icon: const Icon(Icons.refresh_rounded, size: 17),
                label: const Text('Qayta tekshirish'),
              ),
            ],
          ],
        ),
      );
}

/// Payme / Click / Uzum: Rahmat to'lov oynasi ichida ishlaydi — yoqish
/// uchun Rahmat ulangan bo'lishi kerak (server ham rad etadi). O'chirish
/// har doim mumkin.
class _PayMethodDetail extends StatelessWidget {
  const _PayMethodDetail({
    required this.name,
    required this.enabled,
    required this.rahmatConnected,
    required this.fiscalReady,
    required this.canEnable,
    required this.busy,
    required this.onChanged,
    required this.onOpenRahmat,
  });

  final String name;
  final bool enabled;
  final bool rahmatConnected;
  final bool fiscalReady;
  final bool canEnable;
  final bool busy;
  final ValueChanged<bool> onChanged;
  final VoidCallback onOpenRahmat;

  @override
  Widget build(BuildContext context) {
    final locked = !enabled && !canEnable;
    return _Panel(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SwitchListTile(
            key: const ValueKey('pay-method-switch'),
            contentPadding: EdgeInsets.zero,
            value: enabled,
            activeTrackColor: OnDexColors.success,
            onChanged: busy || locked ? null : onChanged,
            title: Text('$name orqali to\'lovni qabul qilish',
                style: const TextStyle(
                    fontSize: 14.5,
                    fontWeight: FontWeight.w700,
                    color: OnDexColors.ink)),
            subtitle: Text(
                'Yoqilsa mijoz to\'lov oynasida $name\'ni tanlaydi. Pul Rahmat '
                '(Multicard) orqali restoran hisobiga tushadi.',
                style: const TextStyle(
                    fontSize: 12.5, color: OnDexColors.inkDim)),
          ),
          if (!rahmatConnected) ...[
            const SizedBox(height: 10),
            RahmatWarning(enabled
                ? 'Rahmat hisobi ulanmagan — $name yoqilgan bo\'lsa ham mijozga '
                    'ko\'rinmaydi.'
                : 'Avval Rahmat (Multicard) hisobini ulang — shundan keyin '
                    '$name yoqiladi.'),
            const SizedBox(height: 12),
            FilledButton.icon(
              key: const ValueKey('open-rahmat'),
              onPressed: onOpenRahmat,
              icon: const Icon(Icons.account_balance_rounded, size: 18),
              label: const Text('Rahmat\'ni ulash'),
            ),
          ] else if (!fiscalReady) ...[
            const SizedBox(height: 10),
            RahmatWarning(
                'Kassada fiskal chek kodlari yo\'q — $name mijozga ko\'rinmaydi. '
                'Rahmat bo\'limida "Fiskal chek" ni sozlang.'),
            const SizedBox(height: 12),
            OutlinedButton.icon(
              key: const ValueKey('open-rahmat-fiscal'),
              onPressed: onOpenRahmat,
              icon: const Icon(Icons.receipt_long_outlined, size: 18),
              label: const Text('Fiskal chekni sozlash'),
            ),
          ],
        ],
      ),
    );
  }
}
