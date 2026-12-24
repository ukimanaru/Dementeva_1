package repository

import (
	"database/sql"
	"expense-tracker/internal/models"
	_ "modernc.org/sqlite"
	"os"
	"strings"
	"time"
)

type Expense = models.Expense
type Category = models.Category
type Stat = models.Stat
type ExpenseRepository struct{ db *sql.DB }

func NewExpenseRepository(path string) (*ExpenseRepository, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("migrations/001_init.sql")
	if err == nil {
		_, err = db.Exec("PRAGMA foreign_keys=ON")
	}
	if err == nil {
		tx, e := db.Begin()
		if e != nil {
			err = e
		} else {
			_, err = tx.Exec(string(migration))
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &ExpenseRepository{db}, nil
}
func (r *ExpenseRepository) Close() error { return r.db.Close() }
func (r *ExpenseRepository) Create(user int, e *Expense) error {
	res, err := r.db.Exec("INSERT INTO expenses(amount,description,date,category_id,user_id) VALUES(?,?,?,?,?)", e.Amount, e.Description, e.Date, e.CategoryID, user)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	e.ID = int(id)
	return err
}

const base = "SELECT e.id,e.amount,e.description,e.date,e.category_id,c.name FROM expenses e JOIN categories c ON e.category_id=c.id"

func (r *ExpenseRepository) GetAll(user, category int, from, to string) ([]Expense, error) {
	q := base + " WHERE e.user_id=?"
	args := []any{user}
	if category > 0 {
		q += " AND e.category_id=?"
		args = append(args, category)
	}
	if from != "" {
		q += " AND e.date>=?"
		args = append(args, from)
	}
	if to != "" {
		q += " AND e.date<=?"
		args = append(args, to)
	}
	rows, err := r.db.Query(q+" ORDER BY e.date DESC,e.id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Expense{}
	for rows.Next() {
		var e Expense
		if err = rows.Scan(&e.ID, &e.Amount, &e.Description, &e.Date, &e.CategoryID, &e.CategoryName); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}
func (r *ExpenseRepository) GetByID(user, id int) (Expense, error) {
	var e Expense
	err := r.db.QueryRow(base+" WHERE e.user_id=? AND e.id=?", user, id).Scan(&e.ID, &e.Amount, &e.Description, &e.Date, &e.CategoryID, &e.CategoryName)
	return e, err
}
func check(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
func (r *ExpenseRepository) Update(user int, e Expense) error {
	return check(r.db.Exec("UPDATE expenses SET amount=?,description=?,date=?,category_id=? WHERE user_id=? AND id=?", e.Amount, e.Description, e.Date, e.CategoryID, user, e.ID))
}
func (r *ExpenseRepository) Delete(user, id int) error {
	return check(r.db.Exec("DELETE FROM expenses WHERE user_id=? AND id=?", user, id))
}
func (r *ExpenseRepository) GetCategories() ([]Category, error) {
	rows, err := r.db.Query("SELECT id,name FROM categories ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Category{}
	for rows.Next() {
		var c Category
		if err = rows.Scan(&c.ID, &c.Name); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}
func (r *ExpenseRepository) CreateUser(email, hash string) error {
	_, err := r.db.Exec("INSERT INTO users(email,password_hash) VALUES(?,?)", email, hash)
	return err
}
func (r *ExpenseRepository) UserByEmail(email string) (int, string, error) {
	var id int
	var hash string
	err := r.db.QueryRow("SELECT id,password_hash FROM users WHERE email=?", email).Scan(&id, &hash)
	return id, hash, err
}
func (r *ExpenseRepository) CreateSession(token string, user int, expires time.Time) error {
	if _, err := r.db.Exec("DELETE FROM sessions WHERE expires_at<=?", time.Now().Unix()); err != nil {
		return err
	}
	_, err := r.db.Exec("INSERT INTO sessions VALUES(?,?,?)", token, user, expires.Unix())
	return err
}
func (r *ExpenseRepository) SessionUser(token string) (int, error) {
	var id int
	err := r.db.QueryRow("SELECT user_id FROM sessions WHERE session_id=? AND expires_at>?", token, time.Now().Unix()).Scan(&id)
	return id, err
}
func (r *ExpenseRepository) DeleteSession(token string) error {
	_, err := r.db.Exec("DELETE FROM sessions WHERE session_id=?", token)
	return err
}
func (r *ExpenseRepository) StatsByCategory(user int, from, to string) ([]Stat, error) {
	q := "SELECT c.name,SUM(e.amount) FROM expenses e JOIN categories c ON c.id=e.category_id WHERE e.user_id=?"
	args := []any{user}
	if from != "" {
		q += " AND e.date>=?"
		args = append(args, from)
	}
	if to != "" {
		q += " AND e.date<=?"
		args = append(args, to)
	}
	return r.stats(q+" GROUP BY c.id,c.name ORDER BY c.id", args...)
}
func (r *ExpenseRepository) StatsByMonth(user int, year string) ([]Stat, error) {
	return r.stats("SELECT substr(date,1,7),SUM(amount) FROM expenses WHERE user_id=? AND substr(date,1,4)=? GROUP BY substr(date,1,7) ORDER BY 1", user, year)
}
func (r *ExpenseRepository) stats(q string, args ...any) ([]Stat, error) {
	rows, err := r.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Stat{}
	for rows.Next() {
		var s Stat
		if err = rows.Scan(&s.Label, &s.Total); err != nil {
			return nil, err
		}
		s.Label = strings.TrimSpace(s.Label)
		list = append(list, s)
	}
	return list, rows.Err()
}
