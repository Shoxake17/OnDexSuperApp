/// Buyurtma qatori nomi tanlangan qo'shimchalari bilan (ONDEXECOSY-683):
/// "Burger (Pishloqli, Tuxum)". Oshxona, chek va affitsiant AYNAN shuni
/// ko'radi — qo'shimcha nomi tushib qolsa taom noto'g'ri tayyorlanadi.
String orderItemTitle(Map<dynamic, dynamic> item) {
  final name = '${item['name'] ?? ''}'.trim();
  final mods = item['modifiers'];
  if (mods is! List || mods.isEmpty) return name;
  final names = [
    for (final m in mods)
      if (m is Map && '${m['name'] ?? ''}'.trim().isNotEmpty) '${m['name']}'.trim()
  ];
  return names.isEmpty ? name : '$name (${names.join(', ')})';
}