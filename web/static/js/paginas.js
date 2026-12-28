/* DaTo: comportamiento propio de cada pantalla. Cada bloque se activa solo
   si la pantalla tiene los elementos que necesita. */
(function () {
  'use strict';
  var App = window.App;
  var $ = window.jQuery;
  function el(sel, raiz) { return (raiz || document).querySelector(sel); }
  function todos(sel, raiz) { return Array.prototype.slice.call((raiz || document).querySelectorAll(sel)); }
  function leerJSON(id) {
    var n = document.getElementById(id);
    if (!n) return null;
    try { return JSON.parse(n.textContent); } catch (e) { return null; }
  }
  function esperar(fn, ms) {
    var t;
    return function () { clearTimeout(t); t = setTimeout(fn, ms); };
  }

  // Selects que recargan la página al cambiar (filtro de año).
  todos('select[data-autoenviar]').forEach(function (s) {
    s.addEventListener('change', function () {
      if (s.dataset.ancla) s.form.action += '#' + s.dataset.ancla;
      s.form.submit();
    });
  });

  // ----- Plan de pagos y datos de un crédito ------------------------------
  function pintarPlan(caja, plan) {
    caja.textContent = '';
    var t = document.createElement('table');
    t.className = 'ui compact unstackable table plan';
    t.innerHTML = '<thead><tr><th>Cuota</th><th>Vence</th><th class="right aligned">Valor</th><th>Estado</th><th>Fecha de pago</th></tr></thead>';
    var cuerpo = document.createElement('tbody');
    (plan || []).forEach(function (f) {
      var tr = document.createElement('tr');
      [f.cuota, f.vencimiento, f.valor_texto, f.estado, f.fecha_pago].forEach(function (v, i) {
        var td = document.createElement('td');
        if (i === 2) td.className = 'right aligned';
        if (i === 3) { var s = document.createElement('span'); s.className = 'estado ' + f.codigo; s.textContent = v; td.appendChild(s); }
        else td.textContent = v;
        tr.appendChild(td);
      });
      cuerpo.appendChild(tr);
    });
    if (!plan || !plan.length) cuerpo.innerHTML = '<tr><td colspan="5" class="vacio">Sin cuotas pendientes.</td></tr>';
    t.appendChild(cuerpo);
    caja.appendChild(t);
  }
  function pintarCredito(raiz, c) {
    todos('[data-c]', raiz).forEach(function (n) { n.textContent = c[n.dataset.c] == null ? '' : c[n.dataset.c]; });
    todos('[data-si]', raiz).forEach(function (n) { n.classList.toggle('oculto', !c[n.dataset.si]); });
    todos('[data-no]', raiz).forEach(function (n) { n.classList.toggle('oculto', !!c[n.dataset.no]); });
    var plan = el('[data-plan]', raiz);
    if (plan) pintarPlan(plan, c.plan);
    raiz.classList.remove('oculto');
  }
  function alElegirCredito(select, raiz, despues) {
    if (!select || !raiz) return;
    function cargar() {
      var id = select.value;
      if (!id) { raiz.classList.add('oculto'); return; }
      App.api('/api/creditos/' + encodeURIComponent(id), null, 'GET').then(function (c) {
        pintarCredito(raiz, c);
        if (despues) despues(c);
      }).catch(function (e) { App.aviso(e.message, 'error'); });
    }
    select.addEventListener('change', cargar);
    if ($) $(select).on('change', cargar);
    return cargar;
  }

  document.addEventListener('DOMContentLoaded', function () {
    // ----- Simulador ------------------------------------------------------
    var sim = el('#simulador');
    if (sim) {
      var calcular = esperar(function () {
        var d = App.leerFormulario(sim);
        var res = el('#resultado-simulador'), cubre = el('#simulador-cubre');
        if (!d.precio) { res.classList.add('oculto'); cubre.classList.add('oculto'); return; }
        App.api('/api/simular', d).then(function (r) {
          cubre.classList.toggle('oculto', !r.cubre);
          res.classList.toggle('oculto', !r.cuota);
          todos('[data-r]', res).forEach(function (n) { n.textContent = r[n.dataset.r] || ''; });
        }).catch(function (e) { App.aviso(e.message, 'error'); });
      }, 250);
      sim.addEventListener('input', calcular);
      sim.addEventListener('change', calcular);
      el('#vista-cliente').addEventListener('change', function () {
        el('#campo-tasa').classList.toggle('oculto', this.checked);
        el('#detalle-simulador').classList.toggle('oculto', this.checked);
      });
      alElegirCredito(el('#credito-paz'), el('#detalle-paz'));
    }

    // ----- Caja -----------------------------------------------------------
    var pago = el('#form-pago');
    if (pago) {
      var actual = null;
      var selCaja = el('#credito-caja');
      var cargarCaja = alElegirCredito(selCaja, el('#detalle-caja'), function (c) { actual = c; });
      function poner(valor) { var m = pago.elements.monto; m.value = String(Math.round(valor)); m.dispatchEvent(new Event('input', { bubbles: true })); }
      el('#usar-cuota').addEventListener('click', function (e) { e.preventDefault(); if (actual) poner(Math.min(actual.cuota_visual, actual.maximo)); });
      el('#usar-paz').addEventListener('click', function (e) { e.preventDefault(); if (actual) poner(actual.maximo); });
      pago.addEventListener('submit', function () {
        var d = App.leerFormulario(pago);
        if (!actual || !d.monto) { App.aviso('Escribe el dinero recibido.', 'error'); return; }
        var texto = 'Vas a registrar ' + App.pesos(d.monto) + ' de ' + actual.cliente + ' con fecha ' + d.fecha + '.';
        if (d.monto >= actual.maximo) texto += ' Con este pago el crédito queda a paz y salvo.';
        App.confirmar(texto, 'Registrar pago').then(function (si) {
          if (!si) return;
          var b = el('[type="submit"]', pago); b.classList.add('loading'); b.disabled = true;
          App.api('/api/pagos', d).then(function (r) {
            App.avisoTrasRecargar(r.mensaje);
            window.location.href = '/caja' + (r.credito_pagado ? '' : '?credito=' + d.id_credito);
          }).catch(function (e) { App.aviso(e.message, 'error'); b.classList.remove('loading'); b.disabled = false; });
        });
      });
      if (selCaja.dataset.preseleccion) {
        if ($) $(selCaja).dropdown('set selected', selCaja.dataset.preseleccion); else selCaja.value = selCaja.dataset.preseleccion;
        if (cargarCaja && !$) cargarCaja();
      }
    }

    // ----- Notificaciones -------------------------------------------------
    var selNot = el('#credito-notificar');
    if (selNot) {
      alElegirCredito(selNot, el('#detalle-notificar'), function (c) {
        el('#mensaje-wa').value = c.mensaje;
        el('#form-notificado').elements.id_credito.value = c.id;
      });
    }

    // ----- Inventario: sugerencias de marca, modelo y capacidad ----------
    var ingreso = el('#form-ingreso');
    if (ingreso) {
      var sug = leerJSON('sugerencias') || {}, caps = leerJSON('capacidades') || {};
      var cat = el('#ing-categoria'), marca = el('#ing-marca');
      function llenar(id, valores) {
        var lista = document.getElementById(id);
        lista.textContent = '';
        (valores || []).forEach(function (v) { var o = document.createElement('option'); o.value = v; lista.appendChild(o); });
      }
      function refrescar() {
        var marcas = sug[cat.value] || {};
        llenar('lista-marcas', Object.keys(marcas).sort());
        llenar('lista-modelos', marcas[marca.value] || []);
        llenar('lista-capacidades', cat.value === 'Computador' ? caps.pc : (cat.value === 'Electrodomesticos' ? caps.electro : caps.moviles));
      }
      cat.addEventListener('change', refrescar);
      marca.addEventListener('input', refrescar);
      refrescar();
    }

    // ----- Ventas ---------------------------------------------------------
    var venta = el('#form-venta');
    if (venta) {
      var tipo = venta.elements.tipo;
      var cuerpoSepare = el('#separe-cuotas tbody');
      var estado = el('#estado-cotizacion');
      function mostrarSegunModalidad() {
        todos('[data-solo]', venta).forEach(function (n) { n.classList.toggle('oculto', n.dataset.solo.split(' ').indexOf(tipo.value) === -1); });
      }
      function cuotasSepare() {
        return todos('tr', cuerpoSepare).map(function (tr) {
          return { valor: Number(App.soloDigitos(el('.dinero', tr).value) || 0), fecha: el('input[type="date"]', tr).value };
        });
      }
      function datosVenta() {
        var d = App.leerFormulario(venta);
        d.plazo = tipo.value === 'separe' ? Number(el('#separe-n').value) || 0 : d.plazo;
        d.cuotas = tipo.value === 'separe' ? cuotasSepare() : [];
        if (tipo.value === 'contado' && !d.fecha_primera_cuota) d.fecha_primera_cuota = d.fecha_venta;
        return d;
      }
      function pintarSepare(sugeridas) {
        cuerpoSepare.textContent = '';
        (sugeridas || []).forEach(function (c, i) {
          var tr = document.createElement('tr');
          tr.innerHTML = '<td>Cuota ' + (i + 1) + '</td><td><input type="text" inputmode="numeric" class="dinero" aria-label="Valor de la cuota ' + (i + 1) + '"></td><td><input type="date" aria-label="Fecha de la cuota ' + (i + 1) + '"></td>';
          el('.dinero', tr).value = String(Math.round(c.valor));
          el('.dinero', tr).dispatchEvent(new Event('input', { bubbles: true }));
          el('input[type="date"]', tr).value = c.fecha;
          cuerpoSepare.appendChild(tr);
        });
      }
      var rehacerSepare = true;
      var cotizar = esperar(function () {
        var d = datosVenta();
        if (!d.precio) return;
        App.api('/api/ventas/cotizar', d).then(function (c) {
          todos('[data-v]', venta).forEach(function (n) { n.textContent = c.textos[n.dataset.v] || '$0'; });
          estado.textContent = '';
          if (tipo.value === 'separe' && rehacerSepare) {
            var s = c.cuotas_sugeridas || [];
            // Los pesos que sobran por el redondeo se suman a la última cuota.
            if (s.length) { var suma = s.reduce(function (a, x) { return a + x.valor; }, 0); s[s.length - 1].valor += Math.round(c.financiado - suma); }
            pintarSepare(s);
          }
        }).catch(function (e) { estado.textContent = e.message; });
      }, 300);
      todos('[data-modalidad]', venta).forEach(function (a) {
        a.addEventListener('click', function () {
          todos('[data-modalidad]', venta).forEach(function (o) { o.classList.toggle('active', o === a); o.setAttribute('aria-checked', o === a); });
          tipo.value = a.dataset.modalidad;
          rehacerSepare = true;
          mostrarSegunModalidad(); cotizar();
        });
      });
      venta.addEventListener('input', function (e) { rehacerSepare = !e.target.closest('#separe-cuotas'); cotizar(); });
      venta.addEventListener('change', function (e) { rehacerSepare = !e.target.closest('#separe-cuotas'); cotizar(); });
      if ($) {
        $(venta).find('select').on('change', function () { rehacerSepare = true; cotizar(); });
        // Al elegir equipos se propone como precio la suma de sus precios sugeridos.
        $('#venta-equipos').on('change', function () {
          var total = 0;
          todos('option', this).forEach(function (o) { if (o.selected) total += Number(o.dataset.precio || 0); });
          var p = venta.elements.precio;
          if (total > 0 && (!p.value || p.dataset.auto === '1')) { p.value = String(Math.round(total)); p.dataset.auto = '1'; p.dispatchEvent(new Event('input', { bubbles: true })); p.dataset.auto = '1'; }
        });
        venta.elements.precio.addEventListener('keydown', function () { this.dataset.auto = ''; });
      }
      venta.addEventListener('submit', function () {
        var d = datosVenta();
        var nombres = { financiado: 'crédito propio', separe: 'Plan Separé', contado: 'contado', fondeo_externo: 'venta de cartera a fondo' };
        App.confirmar('Vas a registrar una venta de ' + App.pesos(d.precio) + ' en modalidad ' + nombres[d.tipo] + '. Los equipos saldrán de bodega.', 'Registrar venta').then(function (si) {
          if (!si) return;
          var b = el('[type="submit"]', venta); b.classList.add('loading'); b.disabled = true;
          App.api('/api/ventas', d).then(function (r) {
            App.avisoTrasRecargar(r.mensaje);
            window.location.href = '/ventas';
          }).catch(function (e) { App.aviso(e.message, 'error'); b.classList.remove('loading'); b.disabled = false; });
        });
      });
      mostrarSegunModalidad();
    }

    // ----- Gráficas -------------------------------------------------------
    var series = leerJSON('series');
    if (series && window.Chart) {
      var estilo = getComputedStyle(document.documentElement);
      var marcaC = estilo.getPropertyValue('--marca').trim() || '#0052D4';
      var tenue = estilo.getPropertyValue('--tenue').trim() || '#64748B';
      var fuente = '"Outfit", system-ui, sans-serif';
      function corto(v) {
        var a = Math.abs(v);
        if (a >= 1e6) return '$' + (v / 1e6).toFixed(a >= 1e7 ? 0 : 1).replace('.', ',') + ' M';
        if (a >= 1e3) return '$' + Math.round(v / 1e3) + ' mil';
        return '$' + v;
      }
      window.Chart.defaults.font.family = fuente;
      window.Chart.defaults.color = tenue;
      var hechas = {};
      function dibujar(lienzo) {
        var nombre = lienzo.dataset.grafica;
        if (hechas[nombre] || !lienzo.offsetParent) return;
        var datos = series[nombre] || [];
        var caja = lienzo.parentNode;
        if (!datos.length) { caja.innerHTML = '<p class="tenue centrado" style="padding-top:110px">Todavía no hay datos para mostrar.</p>'; hechas[nombre] = true; return; }
        var esLinea = lienzo.dataset.tipo === 'linea';
        hechas[nombre] = new window.Chart(lienzo, {
          type: esLinea ? 'line' : 'bar',
          data: {
            labels: datos.map(function (p) { return p.mes; }),
            datasets: [{
              label: lienzo.dataset.etiqueta || '', data: datos.map(function (p) { return p.total; }),
              backgroundColor: esLinea ? 'rgba(0, 82, 212, .08)' : marcaC, borderColor: marcaC, borderWidth: esLinea ? 2 : 0,
              borderRadius: 4, borderSkipped: 'bottom', maxBarThickness: 38, fill: esLinea, tension: 0, pointRadius: datos.length > 24 ? 0 : 4,
              pointBackgroundColor: '#fff', pointBorderColor: marcaC, pointBorderWidth: 2, pointHoverRadius: 6
            }]
          },
          options: {
            responsive: true, maintainAspectRatio: false, interaction: { mode: 'index', intersect: false },
            plugins: {
              legend: { display: false },
              tooltip: { backgroundColor: '#1E293B', padding: 10, cornerRadius: 8, displayColors: false, callbacks: { label: function (c) { return c.dataset.label + ': ' + App.pesos(c.parsed.y); } } }
            },
            scales: {
              x: { grid: { display: false }, border: { color: '#E2E8F0' } },
              y: { beginAtZero: !esLinea || nombre !== 'patrimonio', grid: { color: '#EEF2F6' }, border: { display: false }, ticks: { callback: corto, maxTicksLimit: 6 } }
            }
          }
        });
      }
      function dibujarVisibles() { todos('canvas[data-grafica]').forEach(dibujar); }
      dibujarVisibles();
      document.addEventListener('dato:pestana', dibujarVisibles);
    }
  });
})();
