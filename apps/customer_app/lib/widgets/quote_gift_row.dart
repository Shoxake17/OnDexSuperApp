import 'package:flutter/material.dart';
import 'package:ondex_core/ondex_core.dart';

import '../data/quote_service.dart';
import '../screens/catalog_screen.dart' show kBrand;

/// Aksiya sovg'asi qatori (ONDEXECOSY-690): server savatga o'zi qo'shgan
/// taom. Mijoz uni savatdan o'chira olmaydi - shart bajarilsa sovg'a bor.
class QuoteGiftRow extends StatelessWidget {
  const QuoteGiftRow({super.key, required this.gift});

  final QuoteGift gift;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 10, 16, 10),
      child: Row(
        children: [
          const Icon(Icons.card_giftcard, color: kBrand, size: 26),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  '${gift.name} × ${gift.qty}',
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(
                      fontSize: 15, fontWeight: FontWeight.w600),
                ),
                const Text(
                  'Aksiya sovg\'asi',
                  style: TextStyle(fontSize: 13, color: AppPalette.textFaint),
                ),
              ],
            ),
          ),
          Text(
            gift.totalTiyin <= 0 ? 'Bepul' : formatSum(gift.totalTiyin),
            style: const TextStyle(
                fontSize: 15, fontWeight: FontWeight.w700, color: kBrand),
          ),
        ],
      ),
    );
  }
}
