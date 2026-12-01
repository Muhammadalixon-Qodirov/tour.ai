-- Paketlar: foydalanuvchi o'ziga mos joylarni "likopchaga" yig'adi (nomlanadi, ulashiladi, safarga aylanadi,
-- boshqalar ko'chirib oladi). Vizyon: dasturxondan o'ziga yoqqanini olish, keyin paketlar tavsiya bo'ladi.
CREATE TABLE IF NOT EXISTS packages (
    id          uuid PRIMARY KEY,
    user_id     text NOT NULL REFERENCES users ON DELETE CASCADE,
    name        text NOT NULL,
    city_id     text REFERENCES cities,
    is_public   boolean NOT NULL DEFAULT false,
    copied_from uuid REFERENCES packages ON DELETE SET NULL,  -- qaysi paketdan ko'chirilgan
    copies      integer NOT NULL DEFAULT 0,                    -- necha marta ko'chirib olingan (ommaboplik)
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_packages_user ON packages (user_id);
CREATE INDEX IF NOT EXISTS idx_packages_public ON packages (city_id, copies DESC) WHERE is_public;

CREATE TABLE IF NOT EXISTS package_places (
    package_id uuid NOT NULL REFERENCES packages ON DELETE CASCADE,
    place_id   text NOT NULL REFERENCES places ON DELETE CASCADE,
    position   integer NOT NULL DEFAULT 0,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (package_id, place_id)
);
CREATE INDEX IF NOT EXISTS idx_package_places ON package_places (package_id, position);
