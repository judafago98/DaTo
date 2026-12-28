/* DaTo: comportamiento común de todas las pantallas. Sin dependencias fuera
   de jQuery y Semantic UI, que se sirven desde este mismo servidor. */
(function () {
  'use strict';

  var App = (window.App = {});
  var meta = document.querySelector('meta[name="csrf"]');
  App.csrf = meta ? meta.content : '';

  // ----- Avisos -----------------------------------------------------------
  App.aviso = function (texto, tipo) {
    var caja = document.getElementById('avisos');
    if (!caja || !texto) return;
    var el = document.createElement('div');
    el.className = 'aviso ' + (tipo || '');
    el.setAttribute('role', tipo === 'error' ? 'alert' : 'status');
    el.textContent = texto;
    caja.appendChild(el);
    setTimeout(function () { el.remove(); }, tipo === 'error' ? 9000 : 5000);
  };
  App.avisoTrasRecargar = function (texto) {
    try { sessionStorage.setItem('dato_aviso', texto); } catch (e) { /* sin almacenamiento */ }
  };

  // ----- Peticiones -------------------------------------------------------
  App.api = function (url, datos, metodo) {
    var opciones = {
      method: metodo || 'POST',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': App.csrf, 'Accept': 'application/json' }
    };
    if (opciones.method !== 'GET') {
      opciones.headers['Content-Type'] = 'application/json';
      opciones.body = JSON.stringify(datos || {});
    }
    return fetch(url, opciones).then(function (resp) {
      return resp.json().catch(function () { return { ok: false, error: 'El servidor no respondió como se esperaba.' }; }).then(function (cuerpo) {
        if (resp.status === 401) { window.location.href = '/ingresar'; }
        if (!cuerpo.ok) { throw new Error(cuerpo.error || 'No se pudo completar la operación.'); }
        return cuerpo.data;
      });
    }, function () {
      throw new Error('No hay conexión con el servidor. Revisa tu internet e intenta de nuevo.');
    });
  };

  // ----- Dinero -----------------------------------------------------------
  App.soloDigitos = function (texto) { return String(texto == null ? '' : texto).replace(/[^\d]/g, ''); };
  App.pesos = function (n) {
    n = Math.round(Number(n) || 0);
    var s = String(Math.abs(n)).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
    return (n < 0 ? '-$' : '$') + s;
  };
  function formatearDinero(input) {
    var d = App.soloDigitos(input.value).replace(/^0+(?=\d)/, '');
    input.value = d ? d.replace(/\B(?=(\d{3})+(?!\d))/g, '.') : '';
  }
  document.addEventListener('input', function (e) {
    if (e.target.classList && e.target.classList.contains('dinero')) formatearDinero(e.target);
  });

  // ----- Formularios → JSON ----------------------------------------------
  App.leerFormulario = function (form) {
    var datos = {};
    Array.prototype.forEach.call(form.elements, function (el) {
      if (!el.name || el.disabled) return;
      var tipo = el.dataset.tipo;
      var valor;
      if (el.type === 'checkbox') {
        if (tipo === 'lista') {
          if (!datos[el.name]) datos[el.name] = [];
          if (el.checked) datos[el.name].push(Number(el.value));
          return;
        }
        valor = el.checked;
      } else if (el.type === 'radio') {
        if (!el.checked) return;
        valor = el.value;
      } else if (el.multiple) {
        valor = Array.prototype.filter.call(el.options, function (o) { return o.selected && o.value; }).map(function (o) { return o.value; });
      } else if (el.classList.contains('dinero')) {
        valor = Number(App.soloDigitos(el.value) || 0);
      } else if (tipo === 'numero') {
        valor = Number(String(el.value).replace(',', '.')) || 0;
      } else if (tipo === 'booleano') {
        valor = el.value === '1';
      } else {
        valor = el.value;
      }
      datos[el.name] = valor;
    });
    return datos;
  };

  App.confirmar = function (texto, titulo) {
    return new Promise(function (resolver) {
      var $m = window.jQuery && window.jQuery('#confirmar');
      if (!$m || !$m.length || !$m.modal) { resolver(window.confirm(texto)); return; }
      $m.find('[data-texto]').text(texto);
      $m.find('[data-titulo]').text(titulo || 'Confirmar');
      var decidido = false;
      $m.modal({
        closable: true,
        onApprove: function () { decidido = true; resolver(true); },
        onHidden: function () { if (!decidido) resolver(false); }
      }).modal('show');
    });
  };

  function trasExito(form, datos) {
    var destino = form.dataset.exito || 'recargar';
    var mensaje = (datos && datos.mensaje) || form.dataset.mensaje || 'Guardado.';
    if (destino === 'quedarse') {
      App.aviso(mensaje, 'ok');
      form.dispatchEvent(new CustomEvent('dato:exito', { detail: datos, bubbles: true }));
      return;
    }
    App.avisoTrasRecargar(mensaje);
    if (destino === 'recargar') { window.location.reload(); return; }
    window.location.href = destino.replace(/\{(\w+)\}/g, function (_, k) { return encodeURIComponent(datos && datos[k] != null ? datos[k] : ''); });
  }

  App.enviar = function (form) {
    var boton = form.querySelector('[type="submit"]');
    var seguir = form.dataset.confirma ? App.confirmar(form.dataset.confirma, form.dataset.confirmaTitulo) : Promise.resolve(true);
    return seguir.then(function (si) {
      if (!si) return;
      if (boton) { boton.classList.add('loading', 'disabled'); boton.disabled = true; }
      return App.api(form.dataset.api, App.leerFormulario(form)).then(function (datos) {
        trasExito(form, datos);
      }).catch(function (err) {
        App.aviso(err.message, 'error');
      }).then(function () {
        if (boton) { boton.classList.remove('loading', 'disabled'); boton.disabled = false; }
      });
    });
  };

  document.addEventListener('submit', function (e) {
    var form = e.target;
    if (!form.dataset || !form.dataset.api) return;
    e.preventDefault();
    if (form.dataset.manual !== undefined) return; // lo maneja el código de la pantalla
    App.enviar(form);
  });

  // ----- Copiar al portapapeles ------------------------------------------
  App.copiar = function (texto) {
    function alterno() {
      var t = document.createElement('textarea');
      t.value = texto; t.setAttribute('readonly', ''); t.style.position = 'fixed'; t.style.opacity = '0';
      document.body.appendChild(t); t.select();
      try { document.execCommand('copy'); } catch (e) { /* nada */ }
      t.remove();
    }
    var p = navigator.clipboard && navigator.clipboard.writeText ? navigator.clipboard.writeText(texto).catch(alterno) : Promise.resolve(alterno());
    return p.then(function () { App.aviso('Copiado.', 'ok'); });
  };
  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('[data-copiar]');
    if (!b) return;
    var origen = document.querySelector(b.dataset.copiar);
    if (origen) App.copiar(/^(INPUT|TEXTAREA)$/.test(origen.tagName) ? origen.value : origen.textContent.trim());
  });

  // ----- Tablas: buscar, ordenar y descargar ------------------------------
  function textoCelda(td) { return (td.dataset.valor !== undefined ? td.dataset.valor : td.textContent).trim(); }
  function numeroDe(texto) {
    var limpio = texto.replace(/[$.\s%]/g, '').replace(',', '.');
    return /^-?\d+(\.\d+)?$/.test(limpio) ? Number(limpio) : null;
  }
  function descargarCSV(tabla, nombre) {
    var filas = [];
    tabla.querySelectorAll('tr').forEach(function (tr) {
      if (tr.style.display === 'none' || tr.querySelector('td.vacio')) return;
      var celdas = [];
      tr.querySelectorAll('th, td').forEach(function (c) {
        if (c.dataset.sinExportar !== undefined) return;
        var v = c.textContent.replace(/\s+/g, ' ').trim();
        // Evita que una hoja de cálculo interprete el texto como fórmula.
        if (/^[=+\-@]/.test(v) && numeroDe(v) === null) v = "'" + v;
        celdas.push('"' + v.replace(/"/g, '""') + '"');
      });
      filas.push(celdas.join(';'));
    });
    var blob = new Blob(['\ufeff' + filas.join('\r\n')], { type: 'text/csv;charset=utf-8' });
    var a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = (nombre || 'dato') + '.csv';
    document.body.appendChild(a); a.click(); a.remove();
    setTimeout(function () { URL.revokeObjectURL(a.href); }, 1000);
  }
  function prepararTabla(tabla) {
    var cuerpo = tabla.tBodies[0];
    if (!cuerpo) return;
    var filas = Array.prototype.filter.call(cuerpo.rows, function (tr) { return !tr.querySelector('td.vacio'); });
    var barra = document.createElement('div');
    barra.className = 'herramientas';
    var buscador = document.createElement('div');
    buscador.className = 'ui icon input';
    buscador.innerHTML = '<input type="search" placeholder="Buscar en la tabla…" aria-label="Buscar en la tabla"><i class="search icon"></i>';
    var conteo = document.createElement('span');
    conteo.className = 'conteo';
    var boton = document.createElement('button');
    boton.type = 'button'; boton.className = 'ui basic small button';
    boton.innerHTML = '<i class="download icon"></i>Descargar CSV';
    barra.appendChild(buscador); barra.appendChild(conteo); barra.appendChild(boton);
    var ancla = tabla.closest('.tabla-ancha') || tabla;
    ancla.parentNode.insertBefore(barra, ancla);
    function contar() {
      var visibles = filas.filter(function (tr) { return tr.style.display !== 'none'; }).length;
      conteo.textContent = visibles + (visibles === 1 ? ' registro' : ' registros');
    }
    buscador.querySelector('input').addEventListener('input', function () {
      var q = this.value.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
      filas.forEach(function (tr) {
        var t = tr.textContent.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
        tr.style.display = t.indexOf(q) === -1 ? 'none' : '';
      });
      contar();
    });
    boton.addEventListener('click', function () { descargarCSV(tabla, tabla.dataset.tabla); });
    if (tabla.tHead) {
      Array.prototype.forEach.call(tabla.tHead.rows[0].cells, function (th, i) {
        if (th.dataset.sinOrden !== undefined) return;
        th.dataset.orden = '';
        th.addEventListener('click', function () {
          var asc = th.dataset.orden !== 'asc';
          Array.prototype.forEach.call(tabla.tHead.rows[0].cells, function (o) { if (o.dataset.orden !== undefined) o.dataset.orden = ''; });
          th.dataset.orden = asc ? 'asc' : 'desc';
          filas.sort(function (a, b) {
            var x = textoCelda(a.cells[i]), y = textoCelda(b.cells[i]);
            var nx = numeroDe(x), ny = numeroDe(y);
            var r = nx !== null && ny !== null ? nx - ny : x.localeCompare(y, 'es', { numeric: true });
            return asc ? r : -r;
          });
          filas.forEach(function (tr) { cuerpo.appendChild(tr); });
        });
      });
    }
    contar();
  }

  // ----- Arranque ---------------------------------------------------------
  document.addEventListener('DOMContentLoaded', function () {
    var $ = window.jQuery;
    try {
      var pendiente = sessionStorage.getItem('dato_aviso');
      if (pendiente) { sessionStorage.removeItem('dato_aviso'); App.aviso(pendiente, 'ok'); }
    } catch (e) { /* sin almacenamiento */ }

    document.querySelectorAll('table[data-tabla]').forEach(prepararTabla);
    document.querySelectorAll('input.dinero').forEach(function (i) { if (i.value) formatearDinero(i); });

    document.addEventListener('click', function (e) {
      var fila = e.target.closest && e.target.closest('tr[data-href]');
      if (fila && !e.target.closest('a, button')) window.location.href = fila.dataset.href;
    });

    var cuerpo = document.body;
    var abrir = document.getElementById('abrir-menu');
    var velo = document.getElementById('velo');
    if (abrir) abrir.addEventListener('click', function () { cuerpo.classList.toggle('menu-abierto'); });
    if (velo) velo.addEventListener('click', function () { cuerpo.classList.remove('menu-abierto'); });

    if ($ && $.fn.dropdown) {
      $('select.ui.dropdown').each(function () {
        $(this).dropdown({ fullTextSearch: 'exact', ignoreDiacritics: true, forceSelection: false, clearable: !this.required && !this.multiple, message: { noResults: 'Sin resultados.' } });
      });
    }
    if ($ && $.fn.tab) {
      $('.pestanas').each(function () {
        var $menu = $(this);
        var conHash = this.dataset.sinHash === undefined;
        $menu.find('.item[data-tab]').tab({
          onVisible: function (nombre) {
            if (conHash && history.replaceState) history.replaceState(null, '', '#' + nombre);
            document.dispatchEvent(new CustomEvent('dato:pestana', { detail: nombre }));
          }
        });
        if (conHash && location.hash) {
          var deseada = location.hash.slice(1);
          if ($menu.find('.item[data-tab="' + deseada.replace(/[^\w-]/g, '') + '"]').length) $menu.find('.item').tab('change tab', deseada);
        }
      });
    }
  });
})();
