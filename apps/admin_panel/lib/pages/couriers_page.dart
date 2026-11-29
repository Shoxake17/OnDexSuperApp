import 'package:flutter/material.dart';

import '../api.dart';
import '../live.dart';
import '../widgets/delete_account_action.dart';

class CouriersPage extends StatefulWidget {
  /// [restaurantId] berilsa — restoran moduli ichidagi ko'rinish: faqat shu
  /// restoranning O'Z yetkazib beruvchilari (`restaurant_id` mos keladi).
  ///
  /// [onlyPlatform] — "OnDex kuryerlari": restoranga BOG'LANMAGAN (platformaning
  /// o'z) kuryerlari. Restoranlarning o'z kuryerlari o'z modulida ko'rinadi.
  const CouriersPage({super.key, this.restaurantId, this.onlyPlatform = false});

  final String? restaurantId;
  final bool onlyPlatform;

  @override
  State<CouriersPage> createState() => _CouriersPageState();
}

class _CouriersPageState extends State<CouriersPage> {
  List<dynamic> _list = [];
  bool _loading = true;
  late final LiveRefresher _live;

  @override
  void initState() {
    super.initState();
    _load();
    // Yangi ariza (`courier_registered`) va onlayn holati
    // (`courier_status`) JONLI keladi — tasdiq kutayotgan kuryer
    // ro'yxatda darhol paydo bo'ladi. So'rov sikli zaxira sifatida
    // qoladi (`live.dart`).
    _live = LiveRefresher(
      bus: adminLive,
      onRefresh: _load,
      types: const {'courier_registered', 'courier_status', 'courier_assigned'},
    )..start();
  }

  @override
  void dispose() {
    _live.dispose();
    super.dispose();
  }

  /// Kuryer -> uning akkaunti (PostHog dagi "odam"). Izohi
  /// `restaurants_page.dart` dagi `_posthogButton` da.
  Map<String, ({String userId, String phone, String name})> _accounts = {};

  Future<void> _load() async {
    try {
      var l = await api.couriers();
      final rid = widget.restaurantId;
      if (rid != null && rid.isNotEmpty) {
        // Ro'yxat server tomonda cheklanmagan (hamma kuryer keladi), shuning
        // uchun mijozda ajratish to'liq — hech kim tushib qolmaydi.
        l = l.where((c) => c is Map && c['restaurant_id'] == rid).toList();
      } else if (widget.onlyPlatform) {
        l = l
            .where((c) =>
                c is Map && ((c['restaurant_id'] as String?) ?? '').isEmpty)
            .toList();
      }
      // Xatosi ro'yxatni yiqitmaydi — faqat PostHog tugmasi uchun.
      final acc = await api.accountsByEntity('courier')
          .catchError((_) => <String, ({String userId, String phone, String name})>{});
      if (!mounted) return;
      setState(() {
        _list = l;
        _accounts = acc;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _loading = false);
    }
  }

  /// Kuryer ilovada nima qilgani — seans yozuvi bilan (ilova Android,
  /// ya'ni bu yerda haqiqiy video kabi qayta ko'rish mumkin).
  ///
  /// Izohi `people_page.dart` dagi `_posthogButton` va
  /// `restaurants_page.dart` dagi o'xshash funksiya bilan bir xil.
  ///
  /// NIMA UCHUN IKKALA HOLATDA HAM ICON KO'RINADI:
  ///   * Yashil/Ko'k icon → PostHog ochilgan va havola mavjud
  ///   * Kulrang icon → nima sababdan ishlamasligini SABABI bilan
  ///     (tooltip + snackbar). Avvalgi versiyada bu yerda
  ///     `SizedBox.shrink()` qaytarilgani sababli icon UMUMAN
  ///     ko'rinmaydi va admin "nima uchun yo'q?" degan savol
  ///     doim paydo bo'lardi.
  Widget _posthogButton(Map<String, dynamic> c) {
    final cId = (c['id']?.toString() ?? '').trim();
    final rec = _accounts[cId];
    final userId = rec?.userId ?? '';
    final url = posthogPersonUrl(userId);
    if (url.isEmpty) {
      String reason;
      if (!posthogEnabled) {
        reason = 'Admin panel PostHog kaliti yo\'q (build config)';
      } else if (posthogProjectId.isEmpty) {
        reason = 'PostHog loyiha raqami yo\'q';
      } else if (rec == null) {
        reason = 'Bu kuryerga kirish akkaunti biriktirilmagan'
            ' (users jadvalida entity_id="$cId" bo\'lgan user yo\'q)';
      } else if (userId.isEmpty) {
        reason = 'Kuryer akkauntining user_id si bo\'sh';
      } else {
        reason = '';
      }
      if (reason.isEmpty) return const SizedBox.shrink();
      return IconButton(
        tooltip: 'PostHog yoqilmagan: $reason',
        icon: Icon(Icons.play_circle_outline, color: Colors.grey.shade400),
        onPressed: () => ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('PostHog: $reason')),
        ),
      );
    }
    return IconButton(
      tooltip: 'Ilovada nima qilgani (PostHog)\n\nEslatma: "Person not found" '
          'chiqsa — bu kuryer hali mobil ilovaga PRODUCTION rejimda '
          'hech qachon kirmagan demak.',
      icon: const Icon(Icons.play_circle_outline, color: Color(0xFF1D4AFF)),
      onPressed: () async {
        final ok = await openLegalUrl(url);
        if (!ok && mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Havola ochilmadi')),
          );
        }
      },
    );
  }

  /// Restoranning o'z yetkazib beruvchisimi (`restaurant_id` to'ldirilgan).
  /// Uning kirishi restoran "Xodimlar" bo'limida boshqariladi — bu yerda
  /// tasdiqlash/bloklash tugmasi ko'rsatilmaydi.
  bool _isRestaurantCourier(Map<String, dynamic> c) =>
      (c['restaurant_id'] as String? ?? '').isNotEmpty;

  Future<void> _setApproved(String id, bool approved) async {
    try {
      await api.approveCourier(id, approved);
      _load();
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(
          content: Text(approved
              ? 'Kuryer tasdiqlandi — endi ishlashi mumkin'
              : 'Kuryer bloklandi')));
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text('Xato: $e')));
    }
  }

  /// Kuryer akkauntini o'chiradi.
  ///
  /// So'rov AKKAUNT ID'siga (`user_id`) yuboriladi, kuryer yozuvining
  /// ID'siga emas: o'chirish akkauntga tegishli amal va server o'zi
  /// kuryer yozuvini ham ro'yxatlardan olib tashlaydi.
  Future<void> _delete(Map<String, dynamic> c) async {
    final deleted = await confirmDeleteAccount(
      context,
      id: c['user_id'] as String,
      name: (c['name'] as String?)?.isNotEmpty == true
          ? c['name'] as String
          : '(ismsiz kuryer)',
      phone: (c['phone'] as String?) ?? '',
      extraNote: 'Kuryer ro\'yxatidan ham chiqariladi va boshqa '
          'buyurtma taklifi olmaydi.',
    );
    if (!mounted) return;
    if (deleted) _load();
  }

  @override
  Widget build(BuildContext context) {
    // Restoranning o'z yetkazib beruvchisi tasdiq KUTMAYDI: uning kirishi
    // restoran "Xodimlar" bo'limidagi yozuvga ergashadi (server shu
    // kuryerlar uchun tasdiqlash/bloklashni 409 bilan rad etadi).
    final pending = _list
        .where((c) => c['approved'] != true && !_isRestaurantCourier(c))
        .length;
    return Padding(
      padding: const EdgeInsets.all(24),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Text(widget.onlyPlatform ? 'OnDex kuryerlari' : 'Kuryerlar',
                  style: Theme.of(context).textTheme.headlineMedium),
              const SizedBox(width: 12),
              if (pending > 0)
                Chip(
                  label: Text('$pending ta tasdiq kutmoqda'),
                  backgroundColor: Colors.red.shade100,
                ),
              const Spacer(),
              IconButton(
            tooltip: 'Yangilash', onPressed: _load, icon: const Icon(Icons.refresh)),
            ],
          ),
          const SizedBox(height: 8),
          Text(
              (widget.restaurantId ?? '').isNotEmpty
                  ? 'Bu restoranning o\'z yetkazib beruvchilari. Ularning kirishi restoran '
                      '"Xodimlar" bo\'limida boshqariladi. Bu yerdan akkauntni o\'chirish mumkin.'
                  : 'OnDex kuryerlari hozircha to\'xtatilgan: yetkazib beruvchilarni restoranlar o\'zi qo\'shadi '
                      '("Xodimlar" bo\'limi) va ularning kirishi o\'sha yerda boshqariladi. Bu yerdan akkauntni o\'chirish mumkin.',
              style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(height: 16),
          Expanded(
            child: _loading
                ? const Center(child: CircularProgressIndicator())
                : _list.isEmpty
                    ? Center(
                        child: Text((widget.restaurantId ?? '').isNotEmpty
                            ? 'Bu restoranda hozircha kuryer yo\'q'
                            : 'Hozircha kuryer yo\'q'))
                    : SingleChildScrollView(
                        child: SizedBox(
                          width: double.infinity,
                          child: DataTable(
                            columns: const [
                              DataColumn(label: Text('Ismi')),
                              DataColumn(label: Text('Telefon')),
                              DataColumn(label: Text('Holat')),
                              DataColumn(label: Text('Online')),
                              DataColumn(label: Text('Amal')),
                            ],
                            rows: [
                              for (final c in _list.cast<Map<String, dynamic>>())
                                DataRow(cells: [
                                  DataCell(Text(c['name'] ?? '')),
                                  DataCell(Text(c['phone'] ?? '—')),
                                  DataCell(_isRestaurantCourier(c)
                                      ? Chip(
                                          label: Text(c['approved'] == true
                                              ? 'Restoran kuryeri'
                                              : 'Restoran kuryeri · yopiq'),
                                          backgroundColor:
                                              const Color(0xFFE3F2FD))
                                      : c['approved'] == true
                                          ? const Chip(
                                              label: Text('Tasdiqlangan'),
                                              backgroundColor:
                                                  Color(0xFFD0F0D8))
                                          : const Chip(
                                              label: Text('Kutilmoqda'),
                                              backgroundColor:
                                                  Color(0xFFFFE0B2))),
                                  DataCell(Icon(
                                    c['available'] == true
                                        ? Icons.circle
                                        : Icons.circle_outlined,
                                    size: 14,
                                    color: c['available'] == true
                                        ? Colors.green
                                        : Colors.grey,
                                  )),
                                  DataCell(Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      _posthogButton(c),
                                      // Restoran kuryerini server bu yerda
                                      // tasdiqlash/bloklashni 409 bilan rad
                                      // etadi — tugma ko'rsatilmaydi.
                                      if (_isRestaurantCourier(c))
                                        const Tooltip(
                                          message:
                                              'Kirishi restoran "Xodimlar" bo\'limida boshqariladi',
                                          child: Icon(Icons.storefront_outlined,
                                              color: Colors.grey),
                                        )
                                      else if (c['approved'] == true)
                                        TextButton(
                                            onPressed: () =>
                                                _setApproved(c['id'], false),
                                            child: const Text('Bloklash',
                                                style: TextStyle(
                                                    color: Colors.red)))
                                      else
                                        FilledButton(
                                            onPressed: () =>
                                                _setApproved(c['id'], true),
                                            child: const Text('Tasdiqlash')),
                                      const SizedBox(width: 4),
                                      // `user_id` bo'lmasligi mumkin: kuryer
                                      // yozuvi bor, unga bog'langan akkaunt
                                      // esa yo'q (eski demo ma'lumot).
                                      // Bunday holatda tugma o'chirilgan
                                      // holatda qoladi — bosilganda
                                      // tushunarsiz xato berishdan ko'ra
                                      // sababni tooltip'da aytgan ma'qul.
                                      IconButton(
                                        tooltip: c['user_id'] == null
                                            ? 'Bu kuryerga bog\'langan akkaunt yo\'q'
                                            : 'Akkauntni o\'chirish',
                                        icon: Icon(Icons.delete_outline,
                                            color: c['user_id'] == null
                                                ? Colors.grey
                                                : Colors.red),
                                        onPressed: c['user_id'] == null
                                            ? null
                                            : () => _delete(c),
                                      ),
                                    ],
                                  )),
                                ]),
                            ],
                          ),
                        ),
                      ),
          ),
        ],
      ),
    );
  }
}
