#!/usr/bin/env bash
# Uzum tokenini yangilash. Token ~12 soatda eskiradi; eskirsa narx solishtirishda Uzum ko'rsatilmaydi.
#
# Tokenni qayerdan olish (brauzerda, kompyuterda):
#   1. uzum.uz saytini oching (login shart emas).
#   2. F12 (DevTools) > Network bo'limi.
#   3. Biror narsa qidiring (masalan "daftar").
#   4. ro'yxatda "graphql.uzum.uz" so'rovini toping > Headers > Request Headers > "authorization".
#   5. "Bearer eyJ..." dan boshlanadigan uzun qatorni nusxalang.
#
# Ishlatish:  bash uzum-token.sh
#   (admin email, parol va token so'raladi — hech biri ekranga chiqmaydi)
set -euo pipefail
BASE="https://safar-api.e-investment.uz/api/v1"

read -rp "Admin email: " EMAIL
read -rsp "Admin parol: " PW; echo
read -rsp "Uzum token (Bearer ...): " TOK; echo

j() { python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$1"; }

LOGIN=$(curl -s -X POST "$BASE/admin/auth/login" -H 'Content-Type: application/json' \
  -d "{\"email\":$(j "$EMAIL"),\"password\":$(j "$PW")}")
ADMTOK=$(printf '%s' "$LOGIN" | python3 -c 'import sys,json; print(json.load(sys.stdin).get("token",""))' 2>/dev/null || true)
if [ -z "$ADMTOK" ]; then
  echo "Kirish xato (email yoki parol noto'g'ri):"; printf '%s\n' "$LOGIN"; exit 1
fi

RES=$(curl -s -X POST "$BASE/admin/integrations/uzum" -H "Authorization: Bearer $ADMTOK" \
  -H 'Content-Type: application/json' -d "{\"bearer\":$(j "$TOK")}")
echo "Natija: $RES"
if printf '%s' "$RES" | grep -q '"ready":true'; then
  echo "✓ Uzum tokeni yangilandi. Endi narx solishtirishda Uzum ham ko'rinadi."
else
  echo "✗ Token qabul qilinmadi (muddati o'tgan yoki noto'g'ri). Brauzerdan yangi tokenni oling."
fi
