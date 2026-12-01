package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

type contextKey string

const userIDKey contextKey = "userID"

type PageData struct {
	Expenses   []Expense
	Categories []Category
	CategoryID string
	FromDate   string
	ToDate     string
	Expense    Expense
	Email      string
	Error      string
	Year       int
	Auth       bool
}

var editTemplate = template.Must(template.ParseFiles("templates/edit.html"))
var templates = template.Must(template.New("layout.html").Funcs(template.FuncMap{
	"eqIntString": func(id int, value string) bool { return strconv.Itoa(id) == value },
}).ParseFiles("templates/layout.html", "templates/expenses.html"))
var loginTemplate = template.Must(template.ParseFiles("templates/login.html"))
var registerTemplate = template.Must(template.ParseFiles("templates/register.html"))
var statsTemplate = template.Must(template.ParseFiles("templates/layout.html", "templates/stats.html"))

func main() {
	db, err := sql.Open("sqlite", "expenses.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		log.Fatal(err)
	}

	migration, err := os.ReadFile("migrations/001_init.sql")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		log.Fatal(err)
	}
	if err := ensureUserIDColumn(db); err != nil {
		log.Fatal(err)
	}

	repo := NewExpenseRepository(db)
	mux := http.NewServeMux()

	mux.HandleFunc("/", homePage)
	mux.HandleFunc("/about", aboutPage)
	mux.HandleFunc("/ping", pingPage)
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) { registerPage(repo, w, r) })
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) { loginPage(repo, w, r) })
	mux.HandleFunc("/logout", func(w http.ResponseWriter, r *http.Request) { logoutPage(repo, w, r) })

	mux.Handle("/expenses", requireAuth(repo, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expensesPage(repo, w, r)
	})))
	mux.Handle("/expenses/edit", requireAuth(repo, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		editExpensePage(repo, w, r)
	})))
	mux.Handle("/expenses/delete", requireAuth(repo, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deleteExpensePage(repo, w, r)
	})))
	mux.Handle("/stats", requireAuth(repo, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		statsPage(w, r)
	})))
	mux.Handle("/api/stats/by-category", requireAuth(repo, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		statsByCategory(repo, w, r)
	})))
	mux.Handle("/api/stats/by-month", requireAuth(repo, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		statsByMonth(repo, w, r)
	})))

	log.Println("Сервер запущен: http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}

func ensureUserIDColumn(db *sql.DB) error {
	rows, err := db.Query("PRAGMA table_info(expenses)")
	if err != nil {
		return err
	}
	hasColumn := false
	for rows.Next() {
		var cid int
		var name, dataType string
		var notNull, primaryKey int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		if name == "user_id" {
			hasColumn = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if !hasColumn {
		_, err = db.Exec("ALTER TABLE expenses ADD COLUMN user_id INTEGER REFERENCES users(id)")
	}
	return err
}

func currentUserID(r *http.Request) int {
	id, _ := r.Context().Value(userIDKey).(int)
	return id
}

func requireAuth(repo *ExpenseRepository, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session_id")
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		userID, err := repo.GetUserIDBySession(cookie.Value)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		ctx := context.WithValue(r.Context(), userIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func homePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.Redirect(w, r, "/expenses", http.StatusSeeOther)
}

func aboutPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Write([]byte("Мой личный трекер расходов"))
}

func pingPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Write([]byte("pong"))
}

func registerPage(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		registerTemplate.Execute(w, PageData{})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	email := r.FormValue("email")
	password := r.FormValue("password")
	if email == "" || len(password) < 8 {
		registerTemplate.Execute(w, PageData{Email: email, Error: "Укажите email и пароль не короче 8 символов."})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Не удалось создать пароль", http.StatusInternalServerError)
		return
	}
	userID, err := repo.CreateUser(email, string(hash))
	if err != nil {
		if errors.Is(err, errEmailExists) {
			registerTemplate.Execute(w, PageData{Email: email, Error: "Пользователь с таким email уже существует."})
			return
		}
		http.Error(w, "Не удалось создать пользователя", http.StatusInternalServerError)
		return
	}
	createSession(repo, w, userID)
	http.Redirect(w, r, "/expenses", http.StatusSeeOther)
}

func loginPage(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		loginTemplate.Execute(w, PageData{})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	email := r.FormValue("email")
	password := r.FormValue("password")
	hash, userID, err := repo.GetPasswordHash(email)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		loginTemplate.Execute(w, PageData{Email: email, Error: "Неверный email или пароль."})
		return
	}
	createSession(repo, w, userID)
	http.Redirect(w, r, "/expenses", http.StatusSeeOther)
}

func createSession(repo *ExpenseRepository, w http.ResponseWriter, userID int) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		http.Error(w, "Не удалось создать сессию", http.StatusInternalServerError)
		return
	}
	token := hex.EncodeToString(tokenBytes)
	expires := time.Now().Add(24 * time.Hour)
	if err := repo.CreateSession(token, userID, expires); err != nil {
		http.Error(w, "Не удалось создать сессию", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: "session_id", Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: 86400,
	})
}

func logoutPage(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if cookie, err := r.Cookie("session_id"); err == nil {
		repo.DeleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: "session_id", Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func expensesPage(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	userID := currentUserID(r)
	if r.Method == http.MethodGet {
		categoryID := r.URL.Query().Get("category")
		fromDate := r.URL.Query().Get("from")
		toDate := r.URL.Query().Get("to")
		expenses, err := repo.GetAll(userID, categoryID, fromDate, toDate)
		if err != nil {
			http.Error(w, "Ошибка получения расходов", http.StatusInternalServerError)
			return
		}
		categories, err := repo.GetCategories()
		if err != nil {
			http.Error(w, "Ошибка получения категорий", http.StatusInternalServerError)
			return
		}
		data := PageData{Expenses: expenses, Categories: categories, CategoryID: categoryID, FromDate: fromDate, ToDate: toDate, Auth: true}
		if err := templates.ExecuteTemplate(w, "layout.html", data); err != nil {
			log.Println(err)
		}
		return
	}
	if r.Method == http.MethodPost {
		amount, err := strconv.ParseFloat(r.FormValue("amount"), 64)
		categoryID, categoryErr := strconv.Atoi(r.FormValue("category_id"))
		description, date := r.FormValue("description"), r.FormValue("date")
		if err != nil || categoryErr != nil || amount <= 0 || description == "" || date == "" {
			http.Error(w, "Проверьте введённые данные", http.StatusBadRequest)
			return
		}
		err = repo.Create(userID, Expense{Amount: amount, Description: description, Date: date, CategoryID: categoryID})
		if err != nil {
			http.Error(w, "Не удалось сохранить расход", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/expenses", http.StatusSeeOther)
		return
	}
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func editExpensePage(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	userID := currentUserID(r)
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "Неверный ID расхода", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodGet {
		expense, err := repo.GetByID(userID, id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		categories, err := repo.GetCategories()
		if err != nil {
			http.Error(w, "Ошибка получения категорий", http.StatusInternalServerError)
			return
		}
		if err := editTemplate.Execute(w, PageData{Expense: expense, Categories: categories}); err != nil {
			log.Println(err)
		}
		return
	}
	if r.Method == http.MethodPost {
		amount, err := strconv.ParseFloat(r.FormValue("amount"), 64)
		categoryID, categoryErr := strconv.Atoi(r.FormValue("category_id"))
		description, date := r.FormValue("description"), r.FormValue("date")
		if err != nil || categoryErr != nil || amount <= 0 || description == "" || date == "" {
			http.Error(w, "Проверьте введённые данные", http.StatusBadRequest)
			return
		}
		err = repo.Update(userID, Expense{ID: id, Amount: amount, Description: description, Date: date, CategoryID: categoryID})
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/expenses", http.StatusSeeOther)
		return
	}
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func deleteExpensePage(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.Atoi(r.FormValue("id"))
	if err != nil || id <= 0 {
		http.Error(w, "Неверный ID расхода", http.StatusBadRequest)
		return
	}
	if err := repo.Delete(currentUserID(r), id); err != nil {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/expenses", http.StatusSeeOther)
}

func statsPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	statsTemplate.ExecuteTemplate(w, "layout.html", PageData{Year: time.Now().Year(), Auth: true})
}

func statsByCategory(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	result, err := repo.GetStatsByCategory(currentUserID(r), r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		http.Error(w, "Ошибка получения статистики", http.StatusInternalServerError)
		return
	}
	writeJSON(w, result)
}

func statsByMonth(repo *ExpenseRepository, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	year := time.Now().Year()
	if value := r.URL.Query().Get("year"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 2000 || parsed > 2100 {
			http.Error(w, "Некорректный год", http.StatusBadRequest)
			return
		}
		year = parsed
	}
	result, err := repo.GetStatsByMonth(currentUserID(r), year)
	if err != nil {
		http.Error(w, "Ошибка получения статистики", http.StatusInternalServerError)
		return
	}
	writeJSON(w, result)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Println(err)
	}
}
