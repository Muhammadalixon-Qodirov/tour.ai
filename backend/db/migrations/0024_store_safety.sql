-- 0024: do'kon talablari (Apple 4.8 va 1.2).
-- Sign in with Apple, foydalanuvchini bloklash, ochiq paketga shikoyat.

-- Apple bilan kirish: foydalanuvchi Apple "sub" bo'yicha topiladi (email emas: Apple yashirin relay manzil berishi mumkin).
ALTER TABLE users ADD COLUMN apple_sub text;
-- Apple'dan olingan refresh token: hisob o'chirilganda Apple'da ham bekor qilinadi (Apple 5.1.1(v)).
ALTER TABLE users ADD COLUMN apple_refresh_token text;
CREATE UNIQUE INDEX users_apple_uq ON users (apple_sub) WHERE apple_sub IS NOT NULL;

-- Ochiq identifikator: lentada muallifni bloklash uchun. Ichki user id oshkor qilinmaydi.
ALTER TABLE users ADD COLUMN public_id uuid NOT NULL DEFAULT gen_random_uuid();
CREATE UNIQUE INDEX users_public_id_uq ON users (public_id);

-- user_id bloklagan, blocked_id bloklangan. Lenta va ochiq paketlarda bloklanganlar ko'rinmaydi.
CREATE TABLE user_blocks (
  user_id    text NOT NULL REFERENCES users ON DELETE CASCADE,
  blocked_id text NOT NULL REFERENCES users ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, blocked_id),
  CHECK (user_id <> blocked_id)
);

-- Ochiq paketga shikoyat: postlardagi kabi, 3 ta turli foydalanuvchi shikoyat qilsa paket yashiriladi.
CREATE TABLE package_reports (
  id         bigserial PRIMARY KEY,
  package_id uuid NOT NULL REFERENCES packages ON DELETE CASCADE,
  user_id    text NOT NULL REFERENCES users ON DELETE CASCADE,
  reason     text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (package_id, user_id)
);
-- Moderatsiya: yashirilgan paket ochiq ro'yxatda va begonalarga ko'rinmaydi (egasi o'zinikini ko'radi).
ALTER TABLE packages ADD COLUMN hidden_at timestamptz;
