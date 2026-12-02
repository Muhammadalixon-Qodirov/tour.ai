-- data.egov.uz teatr afishasida narx yo'q, lekin import hamma spektaklni "bepul" (is_free=true) deb yozgan edi.
-- Narx noma'lum: is_free=false, price NULL qoladi (ilova va AI "narxi noma'lum" deydi).
UPDATE events SET is_free = false WHERE id LIKE 'egov-th-%' AND price IS NULL AND is_free;
