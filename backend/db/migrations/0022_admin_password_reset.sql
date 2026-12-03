-- 0021: admin parolini tiklash (forgot password) va parol o'zgarganda eski sessiyalarni bekor qilish.

-- Parol oxirgi marta o'zgargan vaqt. Bundan oldin berilgan admin tokenlari qabul qilinmaydi.
-- NULL: parol hali panel orqali o'zgartirilmagan (eski tokenlar amal qilaveradi).
ALTER TABLE admin_users ADD COLUMN password_changed_at timestamptz;

-- Bir martalik tiklash havolalari. Token o'zi saqlanmaydi, faqat sha256 xeshi.
CREATE TABLE admin_password_resets (
  token_hash text PRIMARY KEY,
  admin_id   text NOT NULL REFERENCES admin_users ON DELETE CASCADE,
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX admin_password_resets_admin_idx ON admin_password_resets (admin_id, created_at DESC);
