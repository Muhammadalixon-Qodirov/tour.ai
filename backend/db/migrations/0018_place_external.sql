-- Tashqi xaritadan (Google/Yandex) boyitilgan ma'lumot keshi: rasm, reyting, hozir ochiqmi.
-- Faqat joy OCHILGANDA, kalit sozlangan bo'lsa to'ldiriladi. Rasm va reyting 30 kungacha keshlanadi
-- (API xarajatini kamaytirish); "hozir ochiq" vaqtga bog'liq — faqat yangi olinganda ko'rsatiladi.
CREATE TABLE IF NOT EXISTS place_external (
    place_id    text PRIMARY KEY REFERENCES places(id) ON DELETE CASCADE,
    source      text NOT NULL,                       -- google | yandex
    found       boolean NOT NULL DEFAULT true,        -- tashqi manbada topildimi (topilmasa qayta urinmaslik uchun)
    photo_url   text,                                 -- o'zimizning media'da saqlangan rasm (kalit mijozga chiqmaydi)
    attribution text,                                 -- rasm muallifi/manbasi (ToS talabi)
    rating      double precision,
    open_now    boolean,
    fetched_at  timestamptz NOT NULL DEFAULT now()
);
