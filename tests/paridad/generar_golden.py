"""Genera los casos esperados ("golden") ejecutando las fórmulas originales.

Uso:  python3 tests/paridad/generar_golden.py

Escribe tests/paridad/golden/*.json. Los números se guardan con repr(), que en
Python conserva el valor binario exacto, de modo que Go los lee idénticos.
La semilla es fija: el resultado es el mismo en cada ejecución.
"""
import calendar
import datetime
import json
import os
import random
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import formulas_legacy as L  # noqa: E402

DESTINO = os.path.join(os.path.dirname(os.path.abspath(__file__)), "golden")
os.makedirs(DESTINO, exist_ok=True)
rnd = random.Random(20261228)

CAPITALES = [100000, 250000, 999999, 1000000, 1234567, 1850000, 2500000, 3999000,
             5000000, 7350000, 12000000, 20000000]
PLAZOS = list(range(1, 25)) + [30, 36, 48, 60, 72]
TASAS = [0.0, 1.0, 2.0, 3.0, 4.0, 5.0]


def guardar(nombre, casos):
    ruta = os.path.join(DESTINO, nombre)
    with open(ruta, "w", encoding="utf-8") as f:
        json.dump(casos, f, ensure_ascii=False, separators=(",", ":"))
        f.write("\n")
    print(f"{nombre}: {len(casos)} casos")


# 1. Cuota fija (simulador y venta)
casos = []
for cap in CAPITALES:
    for plazo in PLAZOS:
        for tasa in TASAS:
            c_fija, total, interes = L.cuota_venta(cap, tasa, plazo)
            casos.append({"capital": cap, "tasa": tasa, "plazo": plazo,
                          "exacta": L.cuota_simulador(cap, tasa, plazo),
                          "guardada": c_fija, "total": total, "interes": interes})
guardar("cuota.json", casos)

# 2. Suma de meses (fines de mes y bisiestos)
casos = []
bases = [datetime.date(2024, 1, 31), datetime.date(2024, 2, 29), datetime.date(2025, 1, 29),
         datetime.date(2025, 1, 30), datetime.date(2025, 1, 31), datetime.date(2025, 3, 31),
         datetime.date(2025, 8, 31), datetime.date(2025, 12, 15), datetime.date(2026, 10, 31),
         datetime.date(2026, 12, 28), datetime.date(2027, 5, 30), datetime.date(2028, 2, 29)]
for b in bases:
    for m in list(range(0, 25)) + [36, 48, 60, 71]:
        casos.append({"base": b.isoformat(), "meses": m, "resultado": L.sumar_meses_exactos(b, m).isoformat()})
guardar("meses.json", casos)

# 3. Imputación de pagos y paz y salvo
casos = []
for _ in range(1500):
    saldo = rnd.choice([rnd.randint(1, 20000000), round(rnd.uniform(0.5, 9000000), 2), rnd.choice(CAPITALES)])
    tasa = rnd.choice(TASAS) / 100.0
    monto = rnd.choice([rnd.randint(1, 3000000), rnd.randint(1000, 500000), int(saldo) + 1, 10000 * rnd.randint(1, 300)])
    interes, cap, cobrado, nuevo = L.imputar_pago(saldo, tasa, monto)
    casos.append({"saldo": saldo, "tasa": tasa, "monto": monto, "interes": interes, "capital": cap,
                  "cobrado": cobrado, "saldo_nuevo": nuevo, "paz_y_salvo": L.paz_y_salvo(saldo, tasa)})
guardar("imputacion.json", casos)

# 4. Cuotas restantes (portal) y recálculo antiguo de cuota
casos = []
for _ in range(1500):
    cap = rnd.choice(CAPITALES)
    tasa_pct = rnd.choice(TASAS)
    plazo = rnd.choice(PLAZOS)
    cuota, _, _ = L.cuota_venta(cap, tasa_pct, plazo)
    saldo = rnd.choice([cap, round(cap * rnd.uniform(0.01, 1.0), 2), rnd.randint(1, cap)])
    tasa = tasa_pct / 100.0
    nueva, previos = L.cuota_reducida(saldo, tasa, float(cuota), plazo)
    casos.append({"saldo": saldo, "tasa": tasa, "cuota": cuota, "plazo": plazo,
                  "restantes_portal": L.meses_restantes_portal(saldo, tasa, float(cuota)),
                  "meses_redondeados": previos, "cuota_reducida_legado": nueva})
guardar("restantes.json", casos)

# 5. Formato de moneda
casos = []
valores = [0, 1, 12, 999, 1000, 9999, 10000, 123456, 999999, 1000000, 1250000, 12345678,
           123456789, 999999999, 1000000000, 1234567890, 98765432101, 999999999999,
           1000000000000, 5123456789012, -1, -999, -1000, -1250000, -1234567890,
           0.4, 0.99, 1.5, 184597.5005, 999.999, -0.5, -184597.99, 30000.0, 845402.06]
valores += [rnd.uniform(-5e9, 5e9) for _ in range(150)]
valores += [rnd.randint(-10**11, 10**13) for _ in range(150)]
for v in valores:
    casos.append({"valor": v, "texto": L.fmt_cop(v)})
guardar("formato.json", casos)

# 6. Plan de pagos: créditos sintéticos con historia de pagos
casos = []
for n in range(500):
    separe = (n % 5 == 0)
    cap = rnd.choice(CAPITALES)
    plazo = rnd.choice([1, 2, 3, 4, 6, 8, 10, 12, 18, 24, 36])
    tasa_pct = 0.0 if separe else rnd.choice(TASAS)
    tasa = tasa_pct / 100.0
    mes_ini = rnd.randint(1, 12)
    dia_ini = min(rnd.choice([1, 5, 10, 15, 28, 30, 31]), calendar.monthrange(2025, mes_ini)[1])
    primera = datetime.date(2025, mes_ini, dia_ini)
    cuota, _, _ = L.cuota_venta(cap, tasa_pct, plazo)
    cuotas_fijas = []
    if separe:
        plazo = rnd.choice([1, 2, 3, 4, 6])
        base = cap // plazo
        montos = [base] * plazo
        montos[-1] = cap - base * (plazo - 1)
        if plazo > 1 and rnd.random() < 0.5:
            mov = rnd.randint(0, base // 2)
            montos[0] += mov
            montos[-1] -= mov
        cuotas_fijas = [{"numero_cuota": i + 1, "monto_esperado": montos[i],
                         "fecha_vencimiento": L.sumar_meses_exactos(primera, i)} for i in range(plazo)]
        cuota = montos[0]

    cred = {"monto_financiado": cap, "tasa_interes_mensual": tasa, "plazo_meses": plazo,
            "valor_cuota": cuota, "valor_cuota_original": cuota if rnd.random() < 0.9 else None,
            "fecha_primera_cuota": primera}

    # Historia: cada pago se imputa con la regla original.
    saldo = float(cap)
    pagos, cap_pag = [], 0.0
    fecha = primera
    for k in range(rnd.randint(0, plazo + 2)):
        if saldo < 1:
            break
        tipo = rnd.random()
        if tipo < 0.6:
            monto = cred["valor_cuota"]
        elif tipo < 0.8:
            monto = max(1000, int(cred["valor_cuota"] * rnd.uniform(0.2, 0.95)))
        else:
            monto = int(cred["valor_cuota"] * rnd.uniform(1.1, 3.0))
        tope = int(L.paz_y_salvo(saldo, tasa)) + 1
        monto = max(1, min(int(monto), tope))
        interes, cap_abono, _, nuevo = L.imputar_pago(saldo, tasa, monto)
        cap_pag += cap_abono
        saldo = nuevo
        pagos.append({"monto_recibido": monto, "fecha_pago": fecha})
        fecha = fecha + datetime.timedelta(days=rnd.randint(5, 45))
        # A veces el abono recalcula la cuota, como en "Reduce el valor de la cuota".
        if not separe and saldo >= 1 and rnd.random() < 0.15:
            nueva, _ = L.cuota_reducida(saldo, tasa, float(cred["valor_cuota"]), plazo)
            cred["valor_cuota"] = nueva

    plan = L.generar_plan_pagos_real(cred, pagos, cap_pag, cuotas_fijas)
    casos.append({
        "credito": {"monto_financiado": cap, "tasa": tasa, "plazo": plazo, "valor_cuota": cred["valor_cuota"],
                    "valor_cuota_original": cred["valor_cuota_original"] or 0,
                    "primera_cuota": primera.isoformat()},
        "pagos": [{"monto": p["monto_recibido"], "fecha": p["fecha_pago"].isoformat()} for p in pagos],
        "capital_abonado": cap_pag,
        "programadas": [{"numero": c["numero_cuota"], "monto": c["monto_esperado"],
                         "vencimiento": c["fecha_vencimiento"].isoformat()} for c in cuotas_fijas],
        "plan": [{"cuota": f["Cuota"],
                  "vencimiento": f["Vencimiento Límite"].isoformat() if isinstance(f["Vencimiento Límite"], datetime.date) else f["Vencimiento Límite"],
                  "valor": f["Valor Exigido"], "estado": f["Estado Actual"], "fecha_pago": f["Fecha de Pago"]} for f in plan],
    })
guardar("plan.json", casos)
