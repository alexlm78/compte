# Compte

## Idea

Una app web donde guardar presupuestos, gastos, pagos, cuentas (varias monedas), validacion con presupuestos, pagos programados, aplicacion de pagos y recordatorios.

## Diseño

### Nombre y concepto
**Compte**  
Palabra limpia, internacional y seria. Transmite “cuenta / contabilidad” sin ser agresiva.

---

### Paleta de colores (Light & Dark)

| Uso                    | Light Mode          | Dark Mode           | Hex       | Notas |
|------------------------|---------------------|---------------------|-----------|-------|
| **Primary**            | Deep Navy           | Soft Off-white      | `#0F2C59` / `#F8FAFC` | Confianza y seriedad |
| **Accent**             | Soft Teal           | Soft Teal           | `#2A9D8F` | Crecimiento / dinero (muy controlado) |
| **Background**         | Cool Gray 50        | Deep Charcoal       | `#F1F5F9` / `#0F172A` | |
| **Surface / Cards**    | White               | Slate 800           | `#FFFFFF` / `#1E293B` | |
| **Text Primary**       | Navy                | Almost White        | `#0F2C59` / `#F8FAFC` | |
| **Text Secondary**     | Slate 500           | Slate 400           | `#64748B` / `#94A3B8` | |
| **Border / Divider**   | Slate 200           | Slate 700           | `#E2E8F0` / `#334155` | |
| **Success**            | Soft Green          | Soft Green          | `#10B981` | Solo para positivos |
| **Danger / Alerta**    | Soft Red            | Soft Red            | `#EF4444` | Muy contenido, no chillón |
| **Warning**            | Soft Amber          | Soft Amber          | `#F59E0B` | |

**Principio de color:**  
El teal (`#2A9D8F`) es el único color “vivo”. Todo lo demás es navy + grises. Esto da sensación de control y profesionalismo.

---

### Tipografía recomendada

- **Títulos / Logo:** Inter o Geist Sans (o SF Pro si es Apple)
- **Cuerpo:** Inter o system-ui
- **Números / montos:** Preferiblemente tabular nums (Inter tiene buen soporte)

Peso sugerido:
- Logo / títulos grandes → Medium o SemiBold
- Texto normal → Regular
- Labels secundarios → Medium

---

### Logo (descripción lista para diseñar o generar)

**Versión principal (recomendada):**
- Wordmark limpio: **Compte**
- A la izquierda un monograma abstracto de la “C”:
  - Una curva suave hacia arriba (sugiere crecimiento)
  - Una línea horizontal delgada que cruza (representa balance / ledger)
- Colores:
  - Light: Navy (`#0F2C59`) + acento teal en el monograma
  - Dark: Off-white + mismo teal

**Versiones que necesitas:**
1. Logo completo horizontal (texto + monograma)
2. Solo monograma (para favicon e ícono de app)
3. Versión solo texto
4. Versión invertida (para fondos oscuros)

Estilo: **plano, sin sombras, sin degradados, vectorial**.

---

### Banner / Header

**Layout recomendado:**
- Fondo limpio (light: `#F1F5F9` / dark: `#0F172A`)
- Izquierda: logo + nombre “Compte”
- Derecha (opcional y muy sutil): líneas finas que sugieren un gráfico de línea ascendente o formas geométricas muy discretas de tarjetas/cuentas
- Mucho espacio en blanco
- Sin ilustraciones complejas ni iconos coloridos

Altura ideal para web: 64–80px en desktop, un poco menos en móvil.

---

### Elementos de estilo adicionales recomendados

| Elemento              | Recomendación |
|-----------------------|-------------|
| **Cards**             | Bordes sutiles, radio 8–12px, sombra muy suave solo en light |
| **Botones primarios** | Fondo navy o teal, texto blanco, radio 8px |
| **Botones secundarios**| Borde + texto navy/teal |
| **Inputs**            | Fondo surface, borde sutil, focus ring en teal |
| **Gráficos**          | Líneas y barras en teal + navy. Evitar arcoíris |
| **Iconos**            | Outline, 1.5–2px de grosor, estilo Phosphor o Lucide |
| **Espaciado**         | Sistema de 4/8px (muy limpio) |

---

### Mood / Personalidad de la marca

- Controlada
- Confiable
- Clara
- Profesional
- Tranquila (nunca ansiosa)

Evitar: neones, rojos fuertes, morados, amarillos brillantes, ilustraciones cartoon.

---

### Prompt para la creacion de imagenes 

Aquí tienes los **prompts listos para copiar y pegar**. Están optimizados para generar resultados limpios, profesionales y consistentes con el estilo que definimos para **Compte**.

---

#### 1. Logo – Modo Light

```
Professional finance app logo for "Compte". Clean minimal wordmark "Compte" in modern geometric sans-serif font. To the left, a refined abstract "C" monogram formed by a gentle upward curve suggesting growth and a thin horizontal line representing balance and ledger. Color palette: deep navy blue (#0F2C59) for the main letterforms and a soft teal accent (#2A9D8F) on the monogram. Pure white background. High-end, trustworthy, calm banking aesthetic. Flat vector style, no gradients, no shadows, no 3D effects. Centered composition with generous negative space. Perfect for web app header and branding.
```

---

#### 2. Logo – Modo Dark

```
Professional finance app logo for "Compte". Clean minimal wordmark "Compte" in modern geometric sans-serif font. To the left, a refined abstract "C" monogram formed by a gentle upward curve suggesting growth and a thin horizontal line representing balance and ledger. Color palette: soft off-white (#F8FAFC) for the main letterforms and a soft teal accent (#2A9D8F) on the monogram. Pure dark charcoal background (#0F172A). High-end, trustworthy, calm banking aesthetic. Flat vector style, no gradients, no shadows, no 3D effects. Centered composition with generous negative space. Perfect for dark mode web app.
```

---

#### 3. Banner – Modo Light (16:9)

```
Wide professional web app banner for finance and budget app named "Compte". Clean horizontal layout. On the left: the word "Compte" in elegant geometric sans-serif in deep navy (#0F2C59), accompanied by a small refined "C" monogram icon in soft teal (#2A9D8F). On the right: very subtle abstract elements — thin elegant lines suggesting a minimal upward line chart and soft geometric shapes representing cards and balances. Background is a very light cool gray (#F1F5F9) with almost invisible delicate geometric patterns. Professional, calm, trustworthy, plenty of whitespace. No bright colors, no clutter, modern fintech style. Flat design.
```

---

#### 4. Banner – Modo Dark (16:9)

```
Wide professional web app banner for finance and budget app named "Compte" in dark mode. Clean horizontal layout. On the left: the word "Compte" in elegant geometric sans-serif in soft off-white (#F8FAFC), accompanied by a small refined "C" monogram icon in soft teal (#2A9D8F). On the right: very subtle abstract elements — thin elegant lines suggesting a minimal upward line chart and soft geometric shapes representing cards and balances. Background is deep charcoal (#0F172A) with almost invisible darker geometric patterns. Professional, calm, trustworthy, plenty of whitespace. No bright colors, no clutter, modern fintech dark mode style. Flat design.
```

---

#### Bonus (recomendado): Solo Monograma / Favicon

```
Minimal abstract monogram logo for finance app "Compte". Refined letter "C" formed by a gentle upward curve suggesting growth and a thin horizontal line representing balance and ledger. Soft teal color (#2A9D8F) on pure white background. Flat vector style, highly simplified, clean, professional. Perfect as app icon and favicon. Centered, lots of negative space.
```

*(Para la versión dark del monograma solo cambia el fondo a `#0F172A` y el color del monograma a `#2A9D8F` o a un off-white si lo prefieres más visible).*

---

### Consejos de uso

- Usa **aspect ratio 1:1** para los logos.
- Usa **aspect ratio 16:9** para los banners.
- Si el generador te da resultados demasiado decorados, añade al final del prompt:  
  `Strictly minimal, flat vector, no extra decorations, no shadows, no gradients.`
- Si quieres el logo más “wordmark only” (sin monograma), elimina la parte del monograma del prompt.
