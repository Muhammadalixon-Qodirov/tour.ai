-- 0017: events.kind ga 'theatre' (teatr spektakllari — data.egov.uz repertuari) turini qo'shish.
ALTER TABLE events DROP CONSTRAINT IF EXISTS events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
  CHECK (kind IN ('festival','concert','fair','exhibition','sport','theatre'));
