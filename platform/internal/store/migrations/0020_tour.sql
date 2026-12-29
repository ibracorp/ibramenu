-- How far each person is with the first look around. "new": the tour opens
-- when they sign in. "guide": the tour is over, and the home page lists what
-- is left to set up. "done": neither is shown.
ALTER TABLE users ADD COLUMN tour TEXT NOT NULL DEFAULT 'new' CHECK (tour IN ('new', 'guide', 'done'));

-- Everyone who was here before the tour existed has found their way already.
-- They can still take it from the Account page.
UPDATE users SET tour = 'done';
