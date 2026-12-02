# Joy takliflari — admin API (frontend uchun)

Foydalanuvchi ilovada "Joy taklif qilish" orqali xaritada yo'q joyni yuboradi: nomi, joylashuvi,
izoh, havola va **5 tagacha rasm + 1 ta video**. Taklif navbatga tushadi. Admin uni ko'radi va
**qabul qiladi** (joy katalogga qo'shiladi, rasmlari bilan) yoki **rad etadi**.

Bu hujjat admin sahifasini yasash uchun kerakli hamma narsani beradi.

Baza manzili: `https://safar-api.e-investment.uz/api/v1`

---

## 1. Admin kirishi

```
POST /admin/auth/login
Content-Type: application/json

{ "email": "admin@...", "password": "..." }
```

Javob `200`:

```json
{ "token": "...", "expiresAt": "2026-12-03T10:00:00Z", "admin": { "id": "...", "email": "...", "name": "...", "role": "..." } }
```

Noto'g'ri parol — `401`. Bitta IP dan tez-tez urinish — `429`.

`token` ni keyingi barcha so'rovlarda yuboring (`expiresAt` dan keyin qayta kirish kerak):

```
Authorization: Bearer <token>
```

Token bo'lmasa yoki muddati o'tgan bo'lsa — `401`.

---

## 2. Takliflar ro'yxati

```
GET /admin/discoveries?status=queued&source=user
```

| Parametr | Qiymatlar | Izoh |
|---|---|---|
| `status` | `queued` (standart), `published`, `rejected`, `duplicate`, `out_of_area` | Qaysi holatdagilar |
| `source` | `user` | **Faqat foydalanuvchi takliflari.** Bermasangiz Wikidata/OSM topilmalari ham aralashadi |
| `city` | `samarkand`, `tashkent`, ... | Shahar bo'yicha (ixtiyoriy) |
| `cursor` | javobdagi `nextCursor` | Keyingi sahifa (har sahifada 50 ta) |

Holatlar ma'nosi:

- `queued` — yangi, tekshirilishi kerak (admin sahifasining asosiy ro'yxati)
- `duplicate` — bunday joy bizda allaqachon bor (`placeId` da o'sha joy)
- `out_of_area` — biz qamrab olgan shaharlardan tashqarida
- `published` — qabul qilingan
- `rejected` — rad etilgan

### Javob

```json
{
  "items": [
    {
      "id": 412,
      "source": "user",
      "name": { "uz": "Mahalla choyxonasi" },
      "location": { "lat": 39.6612, "lng": 66.9671 },
      "cityId": "samarkand",
      "category": "cafe",
      "confidence": 0.62,
      "status": "queued",
      "placeId": null,
      "data": {
        "note": "Mahalladagi eski choyxona, palovi mashhur",
        "instagram": "https://instagram.com/...",
        "website": "https://..."
      },
      "submittedBy": { "id": "u_01J...", "displayName": "Aziz" },
      "media": [
        { "id": "0193f...", "kind": "image", "url": "https://safar-api.e-investment.uz/uploads/0193f....jpg", "width": 1600, "height": 1200, "bytes": 284113 },
        { "id": "0193f...", "kind": "video", "url": "https://safar-api.e-investment.uz/uploads/0193f....mp4", "bytes": 18234991 }
      ],
      "firstSeen": "2026-12-02T09:41:12Z",
      "lastSeen": "2026-12-02T09:41:12Z"
    }
  ],
  "nextCursor": null
}
```

Maydonlar:

| Maydon | Nima ko'rsatish kerak |
|---|---|
| `name.uz` | Joy nomi (foydalanuvchi yozgani) |
| `location` | Xaritada nuqta (taklif shu nuqtada) |
| `category` | Tizim **taxmin qilgan** tur. `null` bo'lishi mumkin. Admin o'zgartirishi mumkin (pastda) |
| `confidence` | Taxmin ishonchi 0..1. Past bo'lsa admin turni o'zi tanlasin |
| `data.note` | Foydalanuvchi izohi |
| `data.instagram` / `data.telegram` / `data.website` | Havolalar — bosiladigan qiling |
| `submittedBy` | Kim yuborgan. `displayName` `null` bo'lishi mumkin — unda "Ismsiz foydalanuvchi" |
| `media` | Rasm va videolar. Bo'sh massiv bo'lishi mumkin |
| `media[].kind` | `image` → `<img>`, `video` → `<video controls>` |
| `firstSeen` | Yuborilgan vaqt |

Video `Range` so'rovlarini qo'llaydi — `<video>` tegi oldinga/orqaga surishni o'zi bajaradi.

---

## 3. Qabul qilish

```
POST /admin/discoveries/{id}/approve
Content-Type: application/json

{
  "category": "cafe",
  "cityId": "samarkand",
  "name": { "uz": "Mahalla choyxonasi", "ru": "Махаллинская чайхана", "en": "Mahalla teahouse" }
}
```

Hamma maydonlar ixtiyoriy — berilmasa taklifdagisi olinadi. Lekin **`category` va `cityId`
oxir-oqibat bo'lishi shart**: taklifda yo'q bo'lsa (`null`), admin tanlab yuborishi kerak, aks holda `400`.

Ruxsat etilgan `category` qiymatlari:
`monument, museum, mosque, bazaar, workshop, gallery, restaurant, cafe, park, viewpoint, ecovillage, theatre, entertainment`

Javob `200`:

```json
{ "placeId": "u-mahalla-choyxonasi-3f2a", "status": "published" }
```

Qabul qilinganda:

- joy katalogga qo'shiladi va ilovada ko'rinadi;
- foydalanuvchi yuborgan **rasmlar** joyning rasmlari bo'ladi (birinchisi muqova). **Video joyga o'tmaydi** — u faqat admin tekshiruvi uchun.

Xatolar:

| Kod | Ma'nosi |
|---|---|
| `400` | `category` yoki `cityId` yo'q / noto'g'ri |
| `404` | Bunday taklif yo'q |
| `409` | Allaqachon ko'rib chiqilgan (boshqa admin qabul qilgan bo'lishi mumkin) — ro'yxatni yangilang |

---

## 4. Rad etish

```
POST /admin/discoveries/{id}/reject
```

Tana kerak emas. Javob `204`. `404` — taklif yo'q yoki allaqachon qabul qilingan.

---

## 5. Admin sahifasi uchun tavsiya

1. **Ro'yxat** — `GET /admin/discoveries?status=queued&source=user`. Har kartada: birinchi rasm
   (bo'lmasa ikonka), nom, shahar, yuborilgan vaqt, kim yuborgan, rasm/video soni.
2. **Batafsil** (karta bosilganda): rasmlar galereyasi, video pleyer, xarita (nuqta), izoh,
   havolalar, tizim taxmin qilgan tur + ishonch.
3. **Amallar**: tur tanlash (ro'yxatdan) + shahar tanlash + nomni tuzatish → "Qabul qilish";
   "Rad etish" (tasdiq so'rab).
4. Yuqorida yorliqlar: Yangi (`queued`) · Takror (`duplicate`) · Hududdan tashqari (`out_of_area`) ·
   Qabul qilingan · Rad etilgan.
5. `duplicate` taklifda `placeId` bor — "Mavjud joyni ochish" havolasini ko'rsating
   (`GET /places/{placeId}`).

---

## Ilova tomoni (ma'lumot uchun)

Foydalanuvchi fayllarni avval birma-bir yuklaydi, keyin taklifni yuboradi:

```
POST /places/suggest/media        multipart/form-data, maydon: file
→ 201 { "id", "kind": "image"|"video", "url", "width", "height", "bytes" }

POST /places/suggest
{ "name", "location": {lat,lng}, "note", "instagram", "telegram", "website", "mediaIds": ["...", "..."] }
→ 202 { "id", "status", "placeId", "suggestedCategory", "confidence", "media": 2 }
```

Cheklovlar: rasm — JPEG/PNG, 8 MB gacha (serverda 1600 px gacha kichraytiriladi, GPS/EXIF o'chiriladi);
video — MP4/MOV, 60 MB gacha; bitta taklifga 5 rasm + 1 video.
