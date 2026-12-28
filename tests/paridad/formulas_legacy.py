"""Fórmulas de la aplicación anterior (app.py, commit e6326f4), copiadas tal cual.

Este archivo es la referencia de paridad: las expresiones aritméticas son las
mismas de app.py, carácter por carácter. Lo único que cambia es que los datos
llegan como argumentos en lugar de leerse de la base o de la pantalla.

No se usa en producción. Solo lo ejecuta generar_golden.py para producir los
casos esperados que luego comprueba `go test ./internal/services`.
"""
import calendar
import datetime
import math


# app.py:126-136
def fmt_cop(val):
    try: val_int = int(float(val))
    except (ValueError, TypeError): return "$0"
    s = f"{val_int:,}"
    is_neg = val_int < 0
    if is_neg: s = s[1:]
    parts = s.split(',')
    if len(parts) == 3: res = f"{parts[0]}'{parts[1]}.{parts[2]}"
    elif len(parts) == 4: res = f"{parts[0]}.{parts[1]}'{parts[2]}.{parts[3]}"
    else: res = s.replace(',', '.')
    return f"-${res}" if is_neg else f"${res}"


# app.py:157-162
def sumar_meses_exactos(fecha_base, meses_a_sumar):
    mes = fecha_base.month - 1 + meses_a_sumar
    año = fecha_base.year + mes // 12
    mes = mes % 12 + 1
    dia = min(fecha_base.day, calendar.monthrange(año, mes)[1])
    return datetime.date(año, mes, dia)


# app.py:757-761 (simulador): cuota sin redondear
def cuota_simulador(sim_capital, sim_tasa, sim_plazo):
    i_m = sim_tasa / 100.0
    sim_cuota = sim_capital * (i_m * (1 + i_m)**sim_plazo) / (((1 + i_m)**sim_plazo) - 1) if sim_tasa > 0 else sim_capital / sim_plazo
    return sim_cuota


# app.py:1334-1339 (venta): cuota guardada
def cuota_venta(m_f, tasa, plazo):
    i_m = tasa / 100.0
    c_fija = int(round(m_f * (i_m * (1 + i_m)**plazo) / (((1 + i_m)**plazo) - 1))) if tasa > 0 else int(round(m_f / plazo))
    total_a_pagar = c_fija * plazo
    total_interes = total_a_pagar - m_f
    return c_fija, total_a_pagar, total_interes


# app.py:1581-1589 (imputación de un pago)
def imputar_pago(s_pend, tasa_interes_mensual, monto):
    interes = round(s_pend * float(tasa_interes_mensual), 2)
    cap_abono = 0.0 if monto <= interes else monto - interes
    interes_cobrado = min(monto, interes)
    nuevo_saldo = s_pend - cap_abono
    return interes, cap_abono, interes_cobrado, nuevo_saldo


# app.py:176-178 (paz y salvo)
def paz_y_salvo(s_act, tasa_interes_mensual):
    paz_y_salvo = s_act + (s_act * float(tasa_interes_mensual))
    if paz_y_salvo < 0: paz_y_salvo = 0
    return paz_y_salvo


# app.py:374-391 (cuotas restantes en el portal)
def meses_restantes_portal(saldo_actual, i_m, cuota_actual):
    if i_m > 0 and cuota_actual > 0:
        val_to_log = 1 - (i_m * saldo_actual / cuota_actual)
        if val_to_log > 0:
            meses_calc = -math.log(val_to_log) / math.log(1 + i_m)
            meses_restantes = math.ceil(round(meses_calc, 4))
        else:
            meses_restantes = 1
    elif i_m == 0 and cuota_actual > 0:
        meses_restantes = math.ceil(round(saldo_actual / cuota_actual, 4))
    else:
        meses_restantes = 0
    if meses_restantes < 0: meses_restantes = 0
    return meses_restantes


# app.py:1595-1615 (abono extra que "reduce" la cuota, con el -1 original)
def cuota_reducida(nuevo_saldo, i_m, cuota_actual, plazo_meses):
    meses_restantes_previos = plazo_meses

    if i_m > 0 and cuota_actual > 0:
        val_to_log = 1 - (i_m * nuevo_saldo / cuota_actual)
        if val_to_log > 0:
            meses_restantes_previos = round(-math.log(val_to_log) / math.log(1 + i_m))
    elif i_m == 0 and cuota_actual > 0:
        meses_restantes_previos = round(nuevo_saldo / cuota_actual)

    meses_restantes_nuevos = meses_restantes_previos - 1
    if meses_restantes_nuevos < 1: meses_restantes_nuevos = 1

    if i_m > 0:
        nueva_cuota = nuevo_saldo * (i_m * (1 + i_m)**meses_restantes_nuevos) / (((1 + i_m)**meses_restantes_nuevos) - 1)
    else:
        nueva_cuota = nuevo_saldo / meses_restantes_nuevos

    return int(round(nueva_cuota)), meses_restantes_previos


# app.py:164-233 (plan de pagos). cred es un dict con las columnas de Creditos;
# pagos_hist son los pagos de cuotas en orden de fecha; cap_pag es la suma de
# capital_abonado; cuotas_fijas son las filas de Cuotas_Programadas.
def generar_plan_pagos_real(cred, pagos_hist, cap_pag, cuotas_fijas):
    pagado_total = sum([float(p['monto_recibido']) for p in pagos_hist])

    s_act = float(cred['monto_financiado']) - cap_pag
    paz_y_salvo = s_act + (s_act * float(cred['tasa_interes_mensual']))
    if paz_y_salvo < 0: paz_y_salvo = 0

    plan, pagado_acum = [], pagado_total

    if cuotas_fijas:
        for idx, c in enumerate(cuotas_fijas):
            esperado = float(c['monto_esperado'])
            if pagado_acum >= esperado:
                est, pagado_acum = 'Pagada', pagado_acum - esperado
                f_pago_mostrar = pagos_hist[idx]['fecha_pago'].strftime('%Y-%m-%d') if idx < len(pagos_hist) else '---'
            elif pagado_acum > 0:
                est, pagado_acum = f'Abono Parcial ({fmt_cop(pagado_acum)})', 0
                f_pago_mostrar = pagos_hist[idx]['fecha_pago'].strftime('%Y-%m-%d') if idx < len(pagos_hist) else '---'
            else:
                est, f_pago_mostrar = 'Pendiente', '---'
            plan.append({'Cuota': f"Número {c['numero_cuota']}", 'Vencimiento Límite': c['fecha_vencimiento'], 'Valor Exigido': fmt_cop(esperado), 'Estado Actual': est, 'Fecha de Pago': f_pago_mostrar})
    else:
        plazo = int(cred['plazo_meses'])
        v_orig = float(cred.get('valor_cuota_original') or cred['valor_cuota'] or 0)
        v_actual = float(cred['valor_cuota'] or 0)
        f_base = cred['fecha_primera_cuota']

        for i in range(1, plazo + 1):
            if not f_base: break
            f_venc = sumar_meses_exactos(f_base, i - 1)

            if pagado_acum >= v_orig and v_orig > 0:
                esperado = v_orig
                est, pagado_acum = 'Pagada', pagado_acum - esperado
                f_pago_mostrar = pagos_hist[i-1]['fecha_pago'].strftime('%Y-%m-%d') if (i-1) < len(pagos_hist) else '---'
            elif pagado_acum > 0:
                esperado = v_actual

                # TOPE INTELIGENTE: Nunca cobrar más del Paz y Salvo
                tope = pagado_acum + paz_y_salvo
                if tope < esperado: esperado = tope

                if pagado_acum >= esperado:
                    est, pagado_acum = 'Pagada', pagado_acum - esperado
                else:
                    est, pagado_acum = f'Abono Parcial ({fmt_cop(pagado_acum)})', 0
                f_pago_mostrar = pagos_hist[i-1]['fecha_pago'].strftime('%Y-%m-%d') if (i-1) < len(pagos_hist) else '---'
            else:
                esperado = v_actual

                # TOPE INTELIGENTE
                if paz_y_salvo < esperado: esperado = paz_y_salvo

                est, f_pago_mostrar = 'Pendiente', '---'

            if esperado >= 1:
                plan.append({'Cuota': f"Mes {i}", 'Vencimiento Límite': f_venc.strftime('%Y-%m-%d'), 'Valor Exigido': fmt_cop(esperado), 'Estado Actual': est, 'Fecha de Pago': f_pago_mostrar})

    return plan
