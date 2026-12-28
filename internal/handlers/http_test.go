package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/judafago98/dato/internal/handlers"
	"github.com/judafago98/dato/internal/pruebas"
)

type navegador struct {
	t    *testing.T
	c    *http.Client
	base string
}

func nuevoNavegador(t *testing.T, base string) *navegador {
	jar, _ := cookiejar.New(nil)
	return &navegador{t: t, base: base, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (n *navegador) get(ruta string) (*http.Response, string) {
	n.t.Helper()
	r, err := n.c.Get(n.base + ruta)
	if err != nil {
		n.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r, string(b)
}

func (n *navegador) form(ruta string, v url.Values) (*http.Response, string) {
	n.t.Helper()
	r, err := n.c.PostForm(n.base+ruta, v)
	if err != nil {
		n.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r, string(b)
}

func (n *navegador) json(ruta, csrf, cuerpo string) (int, map[string]any) {
	n.t.Helper()
	req, _ := http.NewRequest("POST", n.base+ruta, strings.NewReader(cuerpo))
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	r, err := n.c.Do(req)
	if err != nil {
		n.t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return r.StatusCode, m
}

var reCSRF = regexp.MustCompile(`name="csrf" content="([0-9a-f]+)"`)

func csrfDe(html string) string {
	if m := reCSRF.FindStringSubmatch(html); m != nil {
		return m[1]
	}
	return ""
}

func (n *navegador) ingresar(usuario, clave string) (int, string) {
	_, html := n.get("/ingresar")
	r, cuerpo := n.form("/ingresar", url.Values{"csrf_token": {csrfDe(html)}, "usuario": {usuario}, "clave": {clave}})
	return r.StatusCode, cuerpo
}

func servidor(t *testing.T) string {
	svc, cfg := pruebas.Base(t)
	app, err := handlers.Nueva(cfg, svc)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.Rutas())
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSinSesionNoSeEntra(t *testing.T) {
	base := servidor(t)
	n := nuevoNavegador(t, base)
	for _, ruta := range []string{"/panel", "/ventas", "/reportes", "/configuracion", "/portal"} {
		if r, _ := n.get(ruta); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/ingresar" {
			t.Errorf("%s sin sesión: %d → %s", ruta, r.StatusCode, r.Header.Get("Location"))
		}
	}
	if estado, m := n.json("/api/pagos", "", `{}`); estado != http.StatusUnauthorized || m["ok"] != false {
		t.Errorf("API sin sesión: %d %v", estado, m)
	}
	r, _ := n.get("/ingresar")
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if r.Header.Get(h) == "" {
			t.Errorf("falta la cabecera %s", h)
		}
	}
	if !strings.Contains(r.Header.Get("Set-Cookie"), "HttpOnly") || !strings.Contains(r.Header.Get("Set-Cookie"), "SameSite=Lax") {
		t.Errorf("cookie sin protecciones: %s", r.Header.Get("Set-Cookie"))
	}
	if r, _ := n.get("/static/"); r.StatusCode != http.StatusNotFound {
		t.Errorf("no se deben listar carpetas: %d", r.StatusCode)
	}
	if r, _ := n.get("/static/css/app.css"); r.StatusCode != http.StatusOK {
		t.Errorf("estáticos: %d", r.StatusCode)
	}
}

func TestIngresoCSRFYPermisos(t *testing.T) {
	base := servidor(t)
	n := nuevoNavegador(t, base)

	// Sin token CSRF el ingreso no pasa, aunque la clave sea correcta.
	n.get("/ingresar")
	if r, _ := n.form("/ingresar", url.Values{"usuario": {"admin"}, "clave": {"clave-vieja"}}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("ingreso sin CSRF: %d", r.StatusCode)
	}
	if estado, cuerpo := n.ingresar("admin", "mala"); estado != http.StatusUnauthorized || !strings.Contains(cuerpo, "incorrectos") {
		t.Fatalf("clave mala: %d", estado)
	}
	if estado, _ := n.ingresar("admin", "clave-vieja"); estado != http.StatusSeeOther {
		t.Fatalf("ingreso correcto: %d", estado)
	}
	r, html := n.get("/panel")
	if r.StatusCode != http.StatusOK || !strings.Contains(html, "Caja oficial") {
		t.Fatalf("panel: %d", r.StatusCode)
	}
	csrf := csrfDe(html)
	for _, ruta := range []string{"/simulador", "/inventario", "/clientes", "/ventas", "/caja", "/cartera", "/notificaciones", "/historial", "/egresos", "/socios", "/reportes", "/configuracion"} {
		if r, cuerpo := n.get(ruta); r.StatusCode != http.StatusOK || strings.Contains(cuerpo, "error interno") {
			t.Errorf("%s: %d", ruta, r.StatusCode)
		}
	}
	// Operación con y sin token.
	if estado, _ := n.json("/api/clientes", "", `{"documento":"123","nombre":"X"}`); estado != http.StatusForbidden {
		t.Errorf("POST sin CSRF: %d", estado)
	}
	if estado, _ := n.json("/api/clientes", "token-falso", `{"documento":"123","nombre":"X"}`); estado != http.StatusForbidden {
		t.Errorf("POST con CSRF falso: %d", estado)
	}
	if estado, m := n.json("/api/clientes", csrf, `{"documento":"123","nombre":"<script>alert(1)</script>"}`); estado != http.StatusOK || m["ok"] != true {
		t.Fatalf("crear cliente: %d %v", estado, m)
	}
	// El nombre con HTML se muestra escapado.
	if _, cuerpo := n.get("/clientes"); strings.Contains(cuerpo, "<script>alert(1)</script>") || !strings.Contains(cuerpo, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("el nombre del cliente no se escapó al mostrarlo")
	}
	if estado, m := n.json("/api/clientes", csrf, `{"documento":"123","nombre":"Otro"}`); estado != http.StatusConflict {
		t.Errorf("cédula repetida: %d %v", estado, m)
	}
	if estado, _ := n.json("/api/clientes", csrf, `{mal json`); estado != http.StatusBadRequest {
		t.Errorf("JSON inválido: %d", estado)
	}

	// El vendedor solo entra a sus módulos, también por la API.
	v := nuevoNavegador(t, base)
	if estado, _ := v.ingresar("vendedor", "otra-clave-vieja"); estado != http.StatusSeeOther {
		t.Fatalf("ingreso del vendedor: %d", estado)
	}
	_, html = v.get("/panel")
	csrfV := csrfDe(html)
	for ruta, esperado := range map[string]int{"/ventas": 200, "/caja": 200, "/clientes": 200, "/inventario": 403, "/reportes": 403, "/historial": 403, "/configuracion": 403, "/socios": 403, "/egresos": 403} {
		if r, _ := v.get(ruta); r.StatusCode != esperado {
			t.Errorf("vendedor en %s: %d, se esperaba %d", ruta, r.StatusCode, esperado)
		}
	}
	for _, ruta := range []string{"/api/anular/venta", "/api/usuarios", "/api/llave", "/api/egresos/gasto", "/api/socios/pago"} {
		if estado, _ := v.json(ruta, csrfV, `{}`); estado != http.StatusForbidden {
			t.Errorf("vendedor en %s: %d", ruta, estado)
		}
	}
	// Al salir, la sesión deja de servir.
	if r, _ := n.form("/salir", url.Values{"csrf_token": {csrf}}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("salir: %d", r.StatusCode)
	}
	if r, _ := n.get("/panel"); r.StatusCode != http.StatusSeeOther {
		t.Errorf("panel después de salir: %d", r.StatusCode)
	}
}

func TestLimiteDeIntentos(t *testing.T) {
	base := servidor(t)
	n := nuevoNavegador(t, base)
	var ultimo int
	for i := 0; i < 6; i++ {
		ultimo, _ = n.ingresar("admin", "mala")
	}
	if ultimo != http.StatusTooManyRequests {
		t.Fatalf("el sexto intento fallido debía bloquearse: %d", ultimo)
	}
	// Ni con la clave correcta entra mientras dura el bloqueo.
	if estado, _ := n.ingresar("admin", "clave-vieja"); estado != http.StatusTooManyRequests {
		t.Errorf("durante el bloqueo: %d", estado)
	}
	// Portal: 10 consultas por ventana.
	p := nuevoNavegador(t, base)
	_, html := p.get("/ingresar")
	for i := 0; i < 11; i++ {
		r, _ := p.form("/portal/ingresar", url.Values{"csrf_token": {csrfDe(html)}, "documento": {"000"}})
		ultimo = r.StatusCode
	}
	if ultimo != http.StatusTooManyRequests {
		t.Errorf("la consulta 11 del portal debía bloquearse: %d", ultimo)
	}
}

func TestPortalSoloMuestraLoDelCliente(t *testing.T) {
	base := servidor(t)
	adm := nuevoNavegador(t, base)
	adm.ingresar("admin", "clave-vieja")
	_, html := adm.get("/panel")
	csrf := csrfDe(html)
	adm.json("/api/clientes", csrf, `{"documento":"111","nombre":"Ana Uno"}`)
	adm.json("/api/clientes", csrf, `{"documento":"222","nombre":"Beto Dos"}`)
	adm.json("/api/inventario", csrf, `{"categoria":"Celular","marca":"Marca","modelo":"Equipo de Ana","cantidad":1,"imei":"P1","condicion":"Nuevo","id_bolsa":1,"costo":500000,"precio_venta":900000}`)
	adm.json("/api/inventario", csrf, `{"categoria":"Celular","marca":"Marca","modelo":"Equipo de Beto","cantidad":1,"imei":"P2","condicion":"Nuevo","id_bolsa":1,"costo":500000,"precio_venta":900000}`)
	for _, v := range []string{`"id_cliente":1,"imeis":["P1"]`, `"id_cliente":2,"imeis":["P2"]`} {
		if estado, m := adm.json("/api/ventas", csrf, `{"tipo":"financiado",`+v+`,"fecha_venta":"2026-06-01","fecha_primera_cuota":"2026-07-01","precio":900000,"abono_efectivo":100000,"plazo":6,"tasa":3,"id_cuenta":1}`); estado != 200 {
			t.Fatalf("venta: %d %v", estado, m)
		}
	}
	adm.json("/api/llave", csrf, `{"llave":"@LLAVE-PRUEBA","titular":"DaTo"}`)

	cli := nuevoNavegador(t, base)
	_, html = cli.get("/ingresar")
	if r, cuerpo := cli.form("/portal/ingresar", url.Values{"csrf_token": {csrfDe(html)}, "documento": {"999"}}); r.StatusCode != http.StatusUnauthorized || strings.Contains(cuerpo, "no existe") || strings.Contains(cuerpo, "No encontramos") {
		t.Errorf("cédula inexistente: %d", r.StatusCode)
	}
	if r, _ := cli.form("/portal/ingresar", url.Values{"csrf_token": {csrfDe(html)}, "documento": {"111"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("ingreso al portal: %d", r.StatusCode)
	}
	_, portal := cli.get("/portal")
	if !strings.Contains(portal, "Equipo de Ana") || !strings.Contains(portal, "@LLAVE-PRUEBA") {
		t.Error("el portal debía mostrar el crédito de Ana y la llave de pago")
	}
	if _, otro := cli.get("/portal?credito=2"); strings.Contains(otro, "Equipo de Beto") {
		t.Error("un cliente no debe ver el crédito de otro")
	}
	// La sesión de cliente no sirve para el sistema interno.
	if r, _ := cli.get("/panel"); r.StatusCode != http.StatusSeeOther {
		t.Errorf("cliente en /panel: %d", r.StatusCode)
	}
	if estado, _ := cli.json("/api/pagos", csrfDe(portal), `{}`); estado != http.StatusUnauthorized {
		t.Errorf("cliente en la API interna: %d", estado)
	}
	if r, _ := cli.get("/api/creditos/1"); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("cliente consultando créditos por la API: %d", r.StatusCode)
	}
}
