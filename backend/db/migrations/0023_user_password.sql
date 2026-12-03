-- 0022: sayohatchilar uchun email + parol (Google va email-kod bilan bir qatorda).
-- Ro'yxatdan o'tishda email bir marta kod bilan tasdiqlanadi; parolni unutganda ham kod keladi.

ALTER TABLE users ADD COLUMN password_hash text;               -- argon2id; NULL: parol qo'yilmagan (Google yoki kod bilan kirgan)
ALTER TABLE users ADD COLUMN password_changed_at timestamptz;

-- Kodlar endi maqsadi bilan: login (eski email-kod kirishi), signup (ro'yxatdan o'tishni tasdiqlash), reset (parolni tiklash).
ALTER TABLE auth_codes ADD COLUMN purpose text NOT NULL DEFAULT 'login' CHECK (purpose IN ('login', 'signup', 'reset'));
-- signup: tasdiqlangunga qadar parol xeshi va ism shu yerda turadi (hisob faqat tasdiqdan keyin ochiladi).
ALTER TABLE auth_codes ADD COLUMN data jsonb;
DROP INDEX IF EXISTS auth_codes_email_idx;
CREATE INDEX auth_codes_email_idx ON auth_codes (email, purpose, created_at DESC);
