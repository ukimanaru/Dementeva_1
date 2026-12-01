package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var errEmailExists = errors.New("email already exists")

type Expense struct {
	ID           int
	Amount       float64
	Description  string
	Date         string
	CategoryID   int
	CategoryName string
}

type Category struct {
	ID   int
	Name string
}

type CategoryStat struct {
	Category string  `json:"category"`
	Total    float64 `json:"total"`
}

type MonthStat struct {
	Month string  `json:"month"`
	Total float64 `json:"total"`
}

type ExpenseRepository struct {
	db *sql.DB
}

func NewExpenseRepository(db *sql.DB) *ExpenseRepository {
	return &ExpenseRepository{db: db}
}

func (repo *ExpenseRepository) Create(userID int, expense Expense) error {
	_, err := repo.db.Exec(
		"INSERT INTO expenses (amount, description, date, category_id, user_id) VALUES (?, ?, ?, ?, ?)",
		expense.Amount, expense.Description, expense.Date, expense.CategoryID, userID,
	)
	return err
}

func (repo *ExpenseRepository) GetAll(userID int, categoryID, fromDate, toDate string) ([]Expense, error) {
	query := `SELECT expenses.id, expenses.amount, expenses.description, expenses.date,
	                 expenses.category_id, categories.name
	          FROM expenses JOIN categories ON categories.id = expenses.category_id
	          WHERE expenses.user_id = ?`
	args := []any{userID}
	if categoryID != "" {
		query += " AND expenses.category_id = ?"
		args = append(args, categoryID)
	}
	if fromDate != "" {
		query += " AND expenses.date >= ?"
		args = append(args, fromDate)
	}
	if toDate != "" {
		query += " AND expenses.date <= ?"
		args = append(args, toDate)
	}
	query += " ORDER BY expenses.date DESC, expenses.id DESC"
	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	expenses := []Expense{}
	for rows.Next() {
		var expense Expense
		if err := rows.Scan(&expense.ID, &expense.Amount, &expense.Description, &expense.Date, &expense.CategoryID, &expense.CategoryName); err != nil {
			return nil, err
		}
		expenses = append(expenses, expense)
	}
	return expenses, rows.Err()
}

func (repo *ExpenseRepository) GetByID(userID, id int) (Expense, error) {
	var expense Expense
	err := repo.db.QueryRow(
		`SELECT expenses.id, expenses.amount, expenses.description, expenses.date,
		        expenses.category_id, categories.name
		 FROM expenses JOIN categories ON categories.id = expenses.category_id
		 WHERE expenses.id = ? AND expenses.user_id = ?`, id, userID,
	).Scan(&expense.ID, &expense.Amount, &expense.Description, &expense.Date, &expense.CategoryID, &expense.CategoryName)
	return expense, err
}

func (repo *ExpenseRepository) Update(userID int, expense Expense) error {
	result, err := repo.db.Exec(
		`UPDATE expenses SET amount = ?, description = ?, date = ?, category_id = ?
		 WHERE id = ? AND user_id = ?`,
		expense.Amount, expense.Description, expense.Date, expense.CategoryID, expense.ID, userID,
	)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return fmt.Errorf("расход не найден")
	}
	return err
}

func (repo *ExpenseRepository) Delete(userID, id int) error {
	result, err := repo.db.Exec("DELETE FROM expenses WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return fmt.Errorf("расход не найден")
	}
	return err
}

func (repo *ExpenseRepository) GetCategories() ([]Category, error) {
	rows, err := repo.db.Query("SELECT id, name FROM categories ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	categories := []Category{}
	for rows.Next() {
		var category Category
		if err := rows.Scan(&category.ID, &category.Name); err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	return categories, rows.Err()
}

func (repo *ExpenseRepository) CreateUser(email, passwordHash string) (int, error) {
	tx, err := repo.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	result, err := tx.Exec("INSERT INTO users (email, password_hash) VALUES (?, ?)", strings.TrimSpace(strings.ToLower(email)), passwordHash)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return 0, errEmailExists
		}
		return 0, err
	}
	id64, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	var userCount int
	if err := tx.QueryRow("SELECT COUNT(*) FROM users").Scan(&userCount); err != nil {
		return 0, err
	}
	// При первой регистрации переносим старые расходы без владельца в новый аккаунт.
	if userCount == 1 {
		if _, err := tx.Exec("UPDATE expenses SET user_id = ? WHERE user_id IS NULL", id64); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(id64), nil
}

func (repo *ExpenseRepository) GetPasswordHash(email string) (string, int, error) {
	var hash string
	var id int
	err := repo.db.QueryRow("SELECT id, password_hash FROM users WHERE email = ?", strings.TrimSpace(strings.ToLower(email))).Scan(&id, &hash)
	return hash, id, err
}

func (repo *ExpenseRepository) CreateSession(token string, userID int, expires time.Time) error {
	_, err := repo.db.Exec("INSERT INTO sessions (session_id, user_id, expires_at) VALUES (?, ?, ?)",
		token, userID, expires.Format(time.RFC3339))
	return err
}

func (repo *ExpenseRepository) GetUserIDBySession(token string) (int, error) {
	var userID int
	var expires string
	err := repo.db.QueryRow("SELECT user_id, expires_at FROM sessions WHERE session_id = ?", token).Scan(&userID, &expires)
	if err != nil {
		return 0, err
	}
	expiry, err := time.Parse(time.RFC3339, expires)
	if err != nil || time.Now().After(expiry) {
		repo.DeleteSession(token)
		return 0, fmt.Errorf("сессия истекла")
	}
	return userID, nil
}

func (repo *ExpenseRepository) DeleteSession(token string) error {
	_, err := repo.db.Exec("DELETE FROM sessions WHERE session_id = ?", token)
	return err
}

func (repo *ExpenseRepository) GetStatsByCategory(userID int, fromDate, toDate string) ([]CategoryStat, error) {
	query := `SELECT categories.name, COALESCE(SUM(expenses.amount), 0)
	          FROM expenses JOIN categories ON categories.id = expenses.category_id
	          WHERE expenses.user_id = ?`
	args := []any{userID}
	if fromDate != "" {
		query += " AND expenses.date >= ?"
		args = append(args, fromDate)
	}
	if toDate != "" {
		query += " AND expenses.date <= ?"
		args = append(args, toDate)
	}
	query += " GROUP BY categories.id, categories.name ORDER BY SUM(expenses.amount) DESC"
	rows, err := repo.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []CategoryStat{}
	for rows.Next() {
		var item CategoryStat
		if err := rows.Scan(&item.Category, &item.Total); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (repo *ExpenseRepository) GetStatsByMonth(userID, year int) ([]MonthStat, error) {
	start := fmt.Sprintf("%04d-01-01", year)
	end := fmt.Sprintf("%04d-01-01", year+1)
	rows, err := repo.db.Query(
		`SELECT strftime('%m', date) AS month_number, COALESCE(SUM(amount), 0)
		 FROM expenses
		 WHERE user_id = ? AND date >= ? AND date < ?
		 GROUP BY month_number ORDER BY month_number`, userID, start, end,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	months := []MonthStat{}
	names := []string{"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь", "Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь"}
	for rows.Next() {
		var number string
		var total float64
		if err := rows.Scan(&number, &total); err != nil {
			return nil, err
		}
		index, err := time.Parse("01", number)
		if err != nil {
			continue
		}
		months = append(months, MonthStat{Month: names[int(index.Month())-1], Total: total})
	}
	return months, rows.Err()
}
