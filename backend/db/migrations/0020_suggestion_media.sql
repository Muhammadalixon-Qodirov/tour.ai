-- Foydalanuvchi joy taklif qilganda yuboradigan rasm/video. Avval fayl yuklanadi (discovery_id bo'sh),
-- keyin taklif yuborilganda shu taklifga biriktiriladi. Admin taklifni ko'rganda rasm/videoni ham ko'radi;
-- tasdiqlansa rasmlar yangi joyning rasmlari bo'ladi.
CREATE TABLE IF NOT EXISTS suggestion_media (
    id           uuid PRIMARY KEY,
    user_id      text NOT NULL REFERENCES users ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('image', 'video')),
    file         text NOT NULL,          -- uploads/ ichidagi fayl nomi
    url          text NOT NULL,
    width        integer,
    height       integer,
    bytes        bigint NOT NULL,
    discovery_id bigint REFERENCES discoveries ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_suggestion_media_discovery ON suggestion_media (discovery_id);
CREATE INDEX IF NOT EXISTS idx_suggestion_media_user ON suggestion_media (user_id, created_at);
