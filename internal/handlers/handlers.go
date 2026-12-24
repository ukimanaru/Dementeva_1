package handlers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"expense-tracker/internal/models"
	"expense-tracker/internal/repository"
	"golang.org/x/crypto/bcrypt"
)

type App struct {
	repo      *repository.ExpenseRepository
	secret    []byte
	templates map[string]*template.Template
}
type PageData struct {
	Title, Error, Email, CSRF, FromDate, ToDate, Year, AmountText string
	LoggedIn                                                      bool
	Expenses                                                      []models.Expense
	Categories                                                    []models.Category
	Expense                                                       models.Expense
	CategoryID                                                    int
	Total                                                         float64
	Count                                                         int
}
type userKey struct{}
type sessionKey struct{}

const cookieName = "expense_session"

func New(repo *repository.ExpenseRepository, secret string) (*App, error) {
	a := &App{repo: repo, secret: []byte(secret), templates: map[string]*template.Template{}}
	for _, name := range []string{"expenses", "edit", "register", "login", "stats", "about", "404", "500"} {
		t, err := template.New("layout.html").Funcs(template.FuncMap{"money": func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }}).ParseFiles("web/templates/layout.html", "web/templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		a.templates[name] = t
	}
	return a, nil
}
func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/expenses", http.StatusSeeOther) })
	mux.HandleFunc("GET /about", func(w http.ResponseWriter, r *http.Request) {
		a.render(w, r, 200, "about", PageData{Title: "О проекте"})
	})
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("pong")) })
	mux.HandleFunc("GET /register", a.register)
	mux.HandleFunc("POST /register", a.register)
	mux.HandleFunc("GET /login", a.login)
	mux.HandleFunc("POST /login", a.login)
	mux.Handle("POST /logout", a.authorize(http.HandlerFunc(a.logout)))
	mux.Handle("GET /expenses", a.authorize(http.HandlerFunc(a.expenses)))
	mux.Handle("POST /expenses", a.authorize(http.HandlerFunc(a.expenses)))
	mux.Handle("GET /expenses/edit", a.authorize(http.HandlerFunc(a.edit)))
	mux.Handle("POST /expenses/edit", a.authorize(http.HandlerFunc(a.edit)))
	mux.Handle("POST /expenses/delete", a.authorize(http.HandlerFunc(a.delete)))
	mux.Handle("GET /stats", a.authorize(http.HandlerFunc(a.statsPage)))
	mux.Handle("GET /api/stats/by-category", a.authorize(http.HandlerFunc(a.statsCategory)))
	mux.Handle("GET /api/stats/by-month", a.authorize(http.HandlerFunc(a.statsMonth)))
	mux.Handle("GET /expenses/export", a.authorize(http.HandlerFunc(a.export)))
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("web/static"))))
	// ServeMux itself returns 405 for known paths with wrong methods.
	// Distinguish an unknown URL from a known path with an unsupported method.
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if pattern == "" {
			for _, method := range []string{"GET", "POST"} {
				probe := r.Clone(r.Context())
				probe.Method = method
				_, p := mux.Handler(probe)
				if p != "" {
					mux.ServeHTTP(w, r)
					return
				}
			}
			a.render(w, r, 404, "404", PageData{Title: "Страница не найдена"})
			return
		}
		mux.ServeHTTP(w, r)
	})
	return a.logging(a.recovery(a.loadSession(a.sameOrigin(root))))
}
func user(r *http.Request) int       { v, _ := r.Context().Value(userKey{}).(int); return v }
func session(r *http.Request) string { v, _ := r.Context().Value(sessionKey{}).(string); return v }
func (a *App) sign(s string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(s))
	return hex.EncodeToString(m.Sum(nil))
}
func (a *App) cookieToken(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	token, sig, ok := strings.Cut(c.Value, ".")
	if !ok || len(token) != 64 || !hmac.Equal([]byte(sig), []byte(a.sign(token))) {
		return ""
	}
	return token
}
func (a *App) csrf(r *http.Request) string { return a.sign("csrf:" + session(r)) }
func (a *App) loadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token := a.cookieToken(r); token != "" {
			id, err := a.repo.SessionUser(token)
			if err == nil {
				ctx := context.WithValue(r.Context(), userKey{}, id)
				ctx = context.WithValue(ctx, sessionKey{}, token)
				r = r.WithContext(ctx)
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				a.fail(w, r, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (a *App) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			origin := r.Header.Get("Origin")
			if origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
					http.Error(w, "Недопустимый источник запроса", 403)
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				http.Error(w, "Недопустимый источник запроса", 403)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Некорректная форма", 400)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (a *App) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user(r) == 0 {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.Error(w, "Требуется вход", 401)
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		if r.Method == http.MethodPost && !hmac.Equal([]byte(r.FormValue("csrf")), []byte(a.csrf(r))) {
			http.Error(w, "Некорректный токен формы. Обновите страницу.", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (a *App) render(w http.ResponseWriter, r *http.Request, status int, name string, p PageData) {
	p.LoggedIn = user(r) > 0
	p.CSRF = a.csrf(r)
	var b bytes.Buffer
	if err := a.templates[name].ExecuteTemplate(&b, "layout.html", p); err != nil {
		log.Print(err)
		http.Error(w, "Ошибка шаблона", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(b.Bytes())
}
func (a *App) fail(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("Ошибка: %v", err)
	a.render(w, r, 500, "500", PageData{Title: "Ошибка сервера"})
}
func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, 404, "404", PageData{Title: "Страница не найдена"})
}
func emailValid(email string) bool {
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email && len(email) <= 254
}
func (a *App) register(w http.ResponseWriter, r *http.Request) {
	p := PageData{Title: "Регистрация"}
	if r.Method == http.MethodGet {
		a.render(w, r, 200, "register", p)
		return
	}
	p.Email = strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	pw := r.FormValue("password")
	if !emailValid(p.Email) {
		p.Error = "Введите корректный email."
	} else if len(pw) < 8 || len(pw) > 72 {
		p.Error = "Пароль должен содержать от 8 до 72 байт."
	}
	if p.Error != "" {
		a.render(w, r, 400, "register", p)
		return
	}
	if _, _, err := a.repo.UserByEmail(p.Email); err == nil {
		p.Error = "Такой email уже зарегистрирован."
		a.render(w, r, 400, "register", p)
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, err)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err = a.repo.CreateUser(p.Email, string(hash)); err != nil {
		if _, _, e := a.repo.UserByEmail(p.Email); e == nil {
			p.Error = "Такой email уже зарегистрирован."
			a.render(w, r, 400, "register", p)
			return
		}
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	p := PageData{Title: "Вход"}
	if r.Method == http.MethodGet {
		if user(r) > 0 {
			http.Redirect(w, r, "/expenses", 303)
			return
		}
		a.render(w, r, 200, "login", p)
		return
	}
	p.Email = strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	id, hash, err := a.repo.UserByEmail(p.Email)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(r.FormValue("password"))) != nil {
		p.Error = "Неверный email или пароль."
		a.render(w, r, 400, "login", p)
		return
	}
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		a.fail(w, r, err)
		return
	}
	token := hex.EncodeToString(random)
	expires := time.Now().Add(24 * time.Hour)
	if old := session(r); old != "" {
		if err = a.repo.DeleteSession(old); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if err = a.repo.CreateSession(token, id, expires); err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token + "." + a.sign(token), Path: "/", Expires: expires, MaxAge: 86400, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	http.Redirect(w, r, "/expenses", 303)
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.repo.DeleteSession(session(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login", 303)
}
func validDate(s string) bool { _, err := time.Parse("2006-01-02", s); return err == nil }
func validPeriod(from, to string) bool {
	return (from == "" || validDate(from)) && (to == "" || validDate(to)) && (from == "" || to == "" || from <= to)
}
func validCategory(cats []models.Category, id int) bool {
	for _, c := range cats {
		if c.ID == id {
			return true
		}
	}
	return false
}
func readExpense(r *http.Request, cats []models.Category) (models.Expense, string, string) {
	raw := strings.TrimSpace(r.FormValue("amount"))
	amount, err := strconv.ParseFloat(raw, 64)
	category, _ := strconv.Atoi(r.FormValue("category_id"))
	e := models.Expense{Amount: amount, Description: strings.TrimSpace(r.FormValue("description")), Date: r.FormValue("date"), CategoryID: category}
	if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 || amount > 1e12 || math.Abs(amount*100-math.Round(amount*100)) > 0.001 {
		return e, raw, "Введите положительную сумму (до двух знаков после запятой)."
	}
	if e.Description == "" || len([]rune(e.Description)) > 300 {
		return e, raw, "Введите описание (до 300 символов)."
	}
	if !validDate(e.Date) {
		return e, raw, "Введите корректную дату."
	}
	if !validCategory(cats, e.CategoryID) {
		return e, raw, "Выберите существующую категорию."
	}
	return e, raw, ""
}
func (a *App) expenses(w http.ResponseWriter, r *http.Request) {
	p := PageData{Title: "Мои расходы", Expense: models.Expense{Date: time.Now().Format("2006-01-02")}}
	var err error
	p.Categories, err = a.repo.GetCategories()
	if err != nil {
		a.fail(w, r, err)
		return
	}
	status := 200
	if r.Method == http.MethodPost {
		p.Expense, p.AmountText, p.Error = readExpense(r, p.Categories)
		if p.Error == "" {
			if err = a.repo.Create(user(r), &p.Expense); err != nil {
				a.fail(w, r, err)
				return
			}
			http.Redirect(w, r, "/expenses", 303)
			return
		}
		status = 400
	} else {
		q := r.URL.Query()
		raw := q.Get("category")
		p.CategoryID, err = strconv.Atoi(raw)
		if raw != "" && (err != nil || p.CategoryID < 0 || (p.CategoryID > 0 && !validCategory(p.Categories, p.CategoryID))) {
			p.Error = "Некорректная категория фильтра."
			p.CategoryID = 0
			status = 400
		}
		p.FromDate, p.ToDate = q.Get("from"), q.Get("to")
		if !validPeriod(p.FromDate, p.ToDate) {
			p.Error = "Проверьте диапазон дат."
			p.FromDate, p.ToDate = "", ""
			status = 400
		}
	}
	p.Expenses, err = a.repo.GetAll(user(r), p.CategoryID, p.FromDate, p.ToDate)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	for _, e := range p.Expenses {
		p.Total += e.Amount
	}
	p.Count = len(p.Expenses)
	a.render(w, r, status, "expenses", p)
}
func (a *App) edit(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("id")
	if r.Method == http.MethodPost {
		raw = r.FormValue("id")
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id < 1 {
		a.notFound(w, r)
		return
	}
	e, err := a.repo.GetByID(user(r), id)
	if errors.Is(err, sql.ErrNoRows) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	cats, err := a.repo.GetCategories()
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p := PageData{Title: "Редактирование", Categories: cats, Expense: e, AmountText: strconv.FormatFloat(e.Amount, 'f', 2, 64)}
	if r.Method == http.MethodPost {
		p.Expense, p.AmountText, p.Error = readExpense(r, cats)
		p.Expense.ID = id
		if p.Error != "" {
			a.render(w, r, 400, "edit", p)
			return
		}
		if err = a.repo.Update(user(r), p.Expense); errors.Is(err, sql.ErrNoRows) {
			a.notFound(w, r)
			return
		} else if err != nil {
			a.fail(w, r, err)
			return
		}
		http.Redirect(w, r, "/expenses", 303)
		return
	}
	a.render(w, r, 200, "edit", p)
}
func (a *App) delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.FormValue("id"))
	if err != nil || id < 1 {
		a.notFound(w, r)
		return
	}
	err = a.repo.Delete(user(r), id)
	if errors.Is(err, sql.ErrNoRows) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/expenses", 303)
}
func (a *App) statsPage(w http.ResponseWriter, r *http.Request) {
	year := strconv.Itoa(time.Now().Year())
	a.render(w, r, 200, "stats", PageData{Title: "Статистика", Year: year, FromDate: year + "-01-01", ToDate: year + "-12-31"})
}
func (a *App) jsonStats(w http.ResponseWriter, r *http.Request, list []models.Stat, err error) {
	if err != nil {
		log.Print(err)
		http.Error(w, "Ошибка статистики", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(list)
}
func (a *App) statsCategory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if !validPeriod(from, to) {
		http.Error(w, "Некорректный период", 400)
		return
	}
	list, err := a.repo.StatsByCategory(user(r), from, to)
	a.jsonStats(w, r, list, err)
}
func (a *App) statsMonth(w http.ResponseWriter, r *http.Request) {
	year := r.URL.Query().Get("year")
	if year == "" {
		year = strconv.Itoa(time.Now().Year())
	}
	n, err := strconv.Atoi(year)
	if err != nil || len(year) != 4 || n < 1 || n > 9999 {
		http.Error(w, "Некорректный год", 400)
		return
	}
	list, err := a.repo.StatsByMonth(user(r), year)
	if err != nil {
		a.jsonStats(w, r, nil, err)
		return
	}
	totals := map[string]float64{}
	for _, s := range list {
		totals[s.Label] = s.Total
	}
	all := make([]models.Stat, 12)
	for i := 1; i <= 12; i++ {
		label := fmt.Sprintf("%s-%02d", year, i)
		all[i-1] = models.Stat{Label: label, Total: totals[label]}
	}
	a.jsonStats(w, r, all, nil)
}
func safeCSV(s string) string {
	t := strings.TrimLeft(s, " \t\r\n")
	if t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + s
	}
	return s
}
func (a *App) export(w http.ResponseWriter, r *http.Request) {
	list, err := a.repo.GetAll(user(r), 0, "", "")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b bytes.Buffer
	b.WriteString("\ufeff")
	c := csv.NewWriter(&b)
	c.Comma = ';'
	c.Write([]string{"Описание", "Сумма", "Дата", "Категория"})
	for _, e := range list {
		c.Write([]string{safeCSV(e.Description), strings.ReplaceAll(strconv.FormatFloat(e.Amount, 'f', 2, 64), ".", ","), e.Date, e.CategoryName})
	}
	c.Flush()
	if err = c.Error(); err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=expenses-"+time.Now().Format("2006-01-02")+".csv")
	w.Write(b.Bytes())
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(s int) {
	if w.status != 0 {
		return
	}
	w.status = s
	w.ResponseWriter.WriteHeader(s)
}
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}
func (a *App) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			if sw.status == 0 {
				sw.status = 200
			}
			log.Printf("%s %s %d %s", r.Method, r.URL.Path, sw.status, time.Since(start))
		}()
		next.ServeHTTP(sw, r)
	})
}
func (a *App) recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if val := recover(); val != nil {
				log.Printf("Паника: %v", val)
				if sw, ok := w.(*statusWriter); ok && sw.status != 0 {
					return
				}
				a.render(w, r, 500, "500", PageData{Title: "Ошибка сервера"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}
