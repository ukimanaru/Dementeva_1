CREATE TABLE IF NOT EXISTS users (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 email TEXT NOT NULL UNIQUE,
 password_hash TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS categories (
 id INTEGER PRIMARY KEY,
 name TEXT NOT NULL UNIQUE
);
INSERT OR IGNORE INTO categories VALUES
 (1,'Еда'),(2,'Транспорт'),(3,'Жильё'),(4,'Развлечения'),(5,'Покупки'),(6,'Другое');
CREATE TABLE IF NOT EXISTS expenses (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 amount REAL NOT NULL CHECK(amount > 0),
 description TEXT NOT NULL,
 date TEXT NOT NULL,
 category_id INTEGER NOT NULL REFERENCES categories(id),
 user_id INTEGER NOT NULL REFERENCES users(id)
);
CREATE TABLE IF NOT EXISTS sessions (
 session_id TEXT PRIMARY KEY,
 user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS expenses_user_date ON expenses(user_id,date);
