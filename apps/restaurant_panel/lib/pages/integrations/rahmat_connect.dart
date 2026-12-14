import 'package:flutter/material.dart';

import '../../api.dart';
import '../../theme.dart';

/// Rahmat (Multicard) to'lov hisobini ulash/uzish — Integratsiyalar
/// markazidan (ONDEXECOSY-699). Ilgari "Moliya" sahifasida edi; Moliya
/// endi faqat tushum hisobotini ko'rsatadi.

/// Ogohlantirish qutisi (sariq fon).
class RahmatWarning extends StatelessWidget {
  final String text;

  const RahmatWarning(this.text, {super.key});

  @override
  Widget build(BuildContext context) => Container(
        padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
        decoration: BoxDecoration(
            color: OnDexColors.warningBg,
            borderRadius: BorderRadius.circular(10)),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Icon(Icons.warning_amber_rounded,
                size: 18, color: OnDexColors.warning),
            const SizedBox(width: 10),
            Expanded(
              child: Text(text,
                  style:
                      const TextStyle(fontSize: 13, color: OnDexColors.ink)),
            ),
          ],
        ),
      );
}

/// Ulash bosqichi raqami bilan.
class RahmatStep extends StatelessWidget {
  final int n;
  final String text;

  const RahmatStep(this.n, this.text, {super.key});

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 7),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Container(
              width: 20,
              height: 20,
              alignment: Alignment.center,
              decoration: const BoxDecoration(
                  color: OnDexColors.primaryTint, shape: BoxShape.circle),
              child: Text('$n',
                  style: const TextStyle(
                      fontSize: 11.5,
                      fontWeight: FontWeight.w800,
                      color: OnDexColors.primary)),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(text,
                  style: const TextStyle(
                      fontSize: 13, height: 1.45, color: OnDexColors.inkDim)),
            ),
          ],
        ),
      );
}

/// Uzish — tasdiqsiz bajarilmaydi: keyin onlayn to'lovlar to'xtaydi va
/// kalitlarni qaytadan kiritish kerak bo'ladi.
Future<void> confirmRahmatDisconnect(BuildContext context,
    {required VoidCallback onDone}) async {
  final yes = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Rahmat ulanishini uzish'),
      content: const Text(
        'To\'lov kalitlari o\'chiriladi: onlayn to\'lovlar (karta, Payme, '
        'Click, Uzum) to\'xtaydi va Moliya bo\'limi bo\'shab qoladi. '
        'Buyurtmalar va boshqa bo\'limlarga ta\'sir qilmaydi. '
        'Keyinroq kalitlarni qaytadan kiritishingiz mumkin.',
      ),
      actions: [
        TextButton(
            onPressed: () => Navigator.of(ctx).pop(false),
            child: const Text('Bekor qilish')),
        FilledButton(
          onPressed: () => Navigator.of(ctx).pop(true),
          style: FilledButton.styleFrom(backgroundColor: OnDexColors.danger),
          child: const Text('Uzish'),
        ),
      ],
    ),
  );
  if (yes != true || !context.mounted) return;
  try {
    await api.disconnectFinance();
    onDone();
  } catch (e) {
    if (!context.mounted) return;
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text('Uzib bo\'lmadi: $e')));
  }
}

/// To'lov hisobini ulash/kalitlarni yangilash.
///
/// ┌─ NIMA UCHUN UCHTA MAYDON ─────────────────────────────────────────┐
/// Multicard'da do'kon yaratish API'si yo'q: restoran shartnomani o'zi
/// tuzadi va `application_id`, `secret`, kassa raqamini oladi. Panel
/// aynan shularni so'raydi — bank rekvizitlarini EMAS: ular Multicard
/// tomonda, shartnomada.
///
/// ⚠️ `secret` serverga bir marta yuboriladi, u yerda SHIFRLANIB
/// saqlanadi va HECH QACHON qaytarilmaydi. Shuning uchun tahrirlashda
/// maydon bo'sh keladi va uni qaytadan kiritish kerak.
/// └───────────────────────────────────────────────────────────────────┘
Future<void> showRahmatConnectDialog(
  BuildContext context, {
  required String appId,
  required String storeId,
  required VoidCallback onSaved,
}) async {
  final saved = await showDialog<bool>(
    context: context,
    builder: (_) => _ConnectDialog(appId: appId, storeId: storeId),
  );
  if (saved == true) onSaved();
}

class _ConnectDialog extends StatefulWidget {
  final String appId;
  final String storeId;

  const _ConnectDialog({required this.appId, required this.storeId});

  @override
  State<_ConnectDialog> createState() => _ConnectDialogState();
}

class _ConnectDialogState extends State<_ConnectDialog> {
  late final _app = TextEditingController(text: widget.appId);
  final _secret = TextEditingController();
  late final _store = TextEditingController(text: widget.storeId);
  bool _busy = false;
  bool _showSecret = false;
  String? _error;

  /// Server tekshiruvidan qaytgan natija: pul qayerga tushadi.
  /// `null` — hali ulanmagan.
  Map<String, dynamic>? _result;

  @override
  void dispose() {
    _app.dispose();
    _secret.dispose();
    _store.dispose();
    super.dispose();
  }

  Future<void> _connect() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final r = await api.connectFinance(
        applicationId: _app.text.trim(),
        secret: _secret.text.trim(),
        storeId: _store.text.trim(),
      );
      if (!mounted) return;
      // Darhol yopmaymiz: restoran PUL QAYERGA tushishini ko'rib,
      // o'zi tasdiqlashi kerak. Noto'g'ri kassa raqami aynan shu
      // qadamda tutiladi.
      setState(() {
        _busy = false;
        _result = r;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = '$e';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final result = _result;
    return AlertDialog(
      title: Text(result == null ? 'To\'lov hisobini ulash' : 'Ulandi'),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: result == null ? _form() : _summary(result),
        ),
      ),
      actions: result == null
          ? [
              TextButton(
                onPressed:
                    _busy ? null : () => Navigator.of(context).pop(false),
                child: const Text('Bekor qilish'),
              ),
              FilledButton(
                onPressed: _busy ? null : _connect,
                child: _busy
                    ? const SizedBox(
                        width: 16,
                        height: 16,
                        child: CircularProgressIndicator(strokeWidth: 2))
                    : const Text('Tekshirib ulash'),
              ),
            ]
          : [
              FilledButton(
                onPressed: () => Navigator.of(context).pop(true),
                child: const Text('Yopish'),
              ),
            ],
    );
  }

  Widget _form() {
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text(
          'Kalitlarni Multicard (Rahmat) shartnoma tuzilgandan keyin '
          'beradi. OnDex ularni saqlashdan oldin tekshiradi.',
          style: TextStyle(fontSize: 12.5, color: OnDexColors.inkDim),
        ),
        const SizedBox(height: 14),
        TextField(
          controller: _app,
          autofocus: true,
          enabled: !_busy,
          decoration: const InputDecoration(
            labelText: 'application_id',
            hintText: 'masalan: bookcafe_prod',
            border: OutlineInputBorder(),
          ),
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _secret,
          enabled: !_busy,
          obscureText: !_showSecret,
          decoration: InputDecoration(
            labelText: 'secret',
            helperText: widget.appId.isEmpty
                ? null
                : 'Saqlangan kalit ko\'rsatilmaydi — qaytadan kiriting',
            border: const OutlineInputBorder(),
            suffixIcon: IconButton(
              tooltip: _showSecret ? 'Yashirish' : 'Ko\'rsatish',
              icon: Icon(_showSecret
                  ? Icons.visibility_off_outlined
                  : Icons.visibility_outlined),
              onPressed: () => setState(() => _showSecret = !_showSecret),
            ),
          ),
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _store,
          enabled: !_busy,
          decoration: const InputDecoration(
            labelText: 'Kassa raqami (store_id)',
            hintText: 'masalan: 6',
            border: OutlineInputBorder(),
          ),
        ),
        const SizedBox(height: 12),
        const RahmatWarning(
          'Kalitlar pul harakatiga kirish huquqini beradi. Ularni '
          'faqat Multicard bergan ko\'rinishda kiriting va hech kimga '
          'bermang.',
        ),
        if (_error != null) ...[
          const SizedBox(height: 12),
          Text(_error!,
              style:
                  const TextStyle(fontSize: 12.5, color: OnDexColors.danger)),
        ],
      ],
    );
  }

  Widget _summary(Map<String, dynamic> r) {
    String s(String k) => (r[k] as String?)?.trim() ?? '';
    final rows = <(String, String)>[
      ('Kassa', s('store_title').isEmpty ? '№${s('store_id')}' : '${s('store_title')} (№${s('store_id')})'),
      ('Tashkilot', s('merchant_name')),
      ('STIR', s('merchant_tin')),
      ('Hisob raqami', s('account_masked')),
      ('Shartnoma', s('contract_num')),
      ('Shlyuz komissiyasi', s('fee_percent').isEmpty ? '' : '${s('fee_percent')}%'),
    ];
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text(
          'Kalitlar tekshirildi. Karta orqali to\'lovlar quyidagi '
          'hisobga tushadi — tekshiring:',
          style: TextStyle(fontSize: 13, color: OnDexColors.ink),
        ),
        const SizedBox(height: 14),
        for (final (label, value) in rows)
          if (value.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  SizedBox(
                    width: 150,
                    child: Text(label,
                        style: const TextStyle(
                            fontSize: 12.5, color: OnDexColors.inkDim)),
                  ),
                  Expanded(
                    child: Text(value,
                        style: const TextStyle(
                            fontSize: 13.5,
                            fontWeight: FontWeight.w700,
                            color: OnDexColors.ink)),
                  ),
                ],
              ),
            ),
        const SizedBox(height: 6),
        const Text(
          'Rekvizitlar sizniki bo\'lmasa — darhol uzing va kassa '
          'raqamini tekshiring.',
          style: TextStyle(fontSize: 12.5, color: OnDexColors.inkDim),
        ),
      ],
    );
  }
}
