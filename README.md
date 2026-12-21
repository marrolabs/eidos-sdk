# SDK de Eidos

Clientes para la API de facturación electrónica de [Eidos](https://docs.eidos.marrolabs.com) (`/v1`), el servicio de Marro Labs para emitir comprobantes electrónicos del SRI (Ecuador): facturas, notas de crédito y débito, retenciones, guías de remisión y liquidaciones de compra.

**Estado: v0.** La API pública del SDK puede cambiar entre versiones menores hasta la 1.0; el [`CHANGELOG`](go/CHANGELOG.md) lo avisa.

- Go: `github.com/marrolabs/eidos-sdk/go` (esta guía).
- Contrato: [`openapi/v1.json`](openapi/v1.json), copia fijada de <https://api.eidos.marrolabs.com/v1/openapi.json>.
- Documentación de la API: <https://docs.eidos.marrolabs.com>.

## Instalación (Go)

```sh
go get github.com/marrolabs/eidos-sdk/go
```

Requiere Go 1.26 o posterior. La clave de API nunca se lee del entorno: pásela usted, desde su propia configuración o gestor de secretos (en los ejemplos, `loadAPIKey()`).

```go
import eidos "github.com/marrolabs/eidos-sdk/go"

client, err := eidos.NewClient(eidos.WithAPIKey(loadAPIKey()))
if err != nil {
	return err
}
```

`eidos.WithAPIKeyFunc` lee la clave en cada llamada (por ejemplo, de un llavero que el usuario puede cambiar); una función que devuelve texto vacío es un error, nunca una cabecera vacía. `client.WithAPIKey(otra)` devuelve un cliente hermano para probar una clave candidata. Las claves `eid_test_` operan en el ambiente de pruebas del SRI y las `eid_live_` en producción; `eidos.ModeOf(clave)` dice cuál es.

## Primera factura

```go
orderID := "pedido-0001" // derivado de SU documento, sin datos personales
reference := orderID
vat := "4"               // código de IVA; vea client.Catalogs.TaxRates

receipt, err := client.Invoices.Issue(ctx, eidos.InvoiceRequest{
	IssuerID:      issuerID,
	EmissionPoint: eidos.EmissionPointInput{Establishment: "001", Point: "001"},
	Reference:     &reference,
	Buyer: eidos.BuyerInput{
		IDType: eidos.BuyerInputIDTypeFinalConsumer,
		ID:     "9999999999999",
		Name:   "CONSUMIDOR FINAL",
	},
	Items: []eidos.ItemInput{{
		Description: "Servicio de prueba",
		Quantity:    eidos.MustDecimal("1"),
		UnitPrice:   eidos.MustDecimal("10.00"),
		VatCode:     &vat,
	}},
	Payments: []eidos.PaymentInput{{Method: "01", Amount: eidos.MustDecimal("11.50")}},
}, &eidos.IssueOptions{IdempotencyKey: orderID, Wait: 10 * time.Second})
```

Dé siempre su propia `reference` y su propia `IdempotencyKey`, y **guárdelas antes de llamar**:

- La `IdempotencyKey` generada por el SDK (si usted no da una) solo protege dentro de una llamada: se reutiliza en cada reintento, pero se pierde si su proceso muere. Una clave suya, derivada de su documento, permite repetir la llamada más tarde y recibir el mismo comprobante. Va en `Error.IdempotencyKey` y `ConnectionError.IdempotencyKey`.
- La `reference` cubre lo que la clave no: más de 24 horas, otra clave u otro proceso. Es única por emisor y ambiente.
- No ponga datos personales (cédulas, nombres, correos) en la clave ni en la `reference`: aparecen en errores y registros.

**`409 reference_taken`.** Ya existe un comprobante con esa `reference`. El error trae su identificador:

```go
var apiErr *eidos.Error
if errors.Is(err, eidos.ErrReferenceTaken) && errors.As(err, &apiErr) {
	receipt, err = client.Receipts.Get(ctx, apiErr.ReceiptID)
}
```

**La respuesta de la emisión casi nunca trae el resultado del SRI.** El comprobante nace `pending` y el SRI tarda segundos; `Wait` (1 a 30 s) pide a Eidos retener la respuesta hasta que llegue a `authorized` o `rejected`, pero no lo garantiza. Para saber el resultado use `Receipts.Get` con pausas razonables, `Events.Iterate` o el webhook, nunca un bucle sin espera. Si repite una emisión con la misma clave, Eidos responde con la «primera foto»: el comprobante tal como estaba al aceptarse, con un estado que puede ser anterior al actual; consulte `Receipts.Get` para el estado de hoy. `Invoices.Preview` calcula los totales sin emitir (no envía `Idempotency-Key`).

Las demás emisiones (`CreditNotes`, `DebitNotes`, `Withholdings`, `DeliveryGuides`, `PurchaseSettlements`) tienen la misma forma: `Issue`, `Preview` y `Reissue`. `Reissue` con cuerpo `nil` reemite lo guardado, sin comprobar el tipo.

## Errores

Todo error de la API es un `*eidos.Error` con `Status`, `Code`, `Title`, `Detail`, `RequestID` y, según el caso, `Errors` por campo, `RetryAfter`, `IdempotencyKey`, `ReceiptID`, `IssuerID` y `EmissionPointID`. Cada código tiene su valor para `errors.Is`:

```go
var apiErr *eidos.Error
switch {
case errors.Is(err, eidos.ErrInvalidAPIKey):
	// clave inválida o revocada
case errors.As(err, &apiErr):
	log.Printf("eidos %d %s (request_id %s)", apiErr.Status, apiErr.Code, apiErr.RequestID)
case err != nil:
	// ConnectionError (resultado desconocido), DecodeError, o su propio contexto cancelado
}
```

Cite el `RequestID` al pedir soporte. `(*Error).Member(nombre)` da cualquier miembro extra del `Problem`, también los que Eidos agregue después.

- `*eidos.ConnectionError`: no se supo el resultado (red, tiempo agotado). Para una emisión, repita con la misma `IdempotencyKey`.
- `*eidos.DecodeError`: la respuesta fue 2xx pero ilegible; el comprobante existe y repetir con la misma clave lo devuelve.
- Los errores locales (argumentos inválidos) envuelven `eidos.ErrInvalidArgument`.

## Reintentos

Por omisión, hasta 3 reintentos con espera exponencial y fluctuación (500 ms a 8 s). Qué se repite:

- `429`: en todas las llamadas, esperando su `Retry-After` si no pasa de `MaxRetryAfter` (30 s); uno más largo se devuelve como error.
- `503`: en todas las llamadas, respetando `Retry-After` igual que el `429`; la subida de la firma solo ante `upload_busy`.
- `502` y `504`: en las lecturas (`GET`, `PUT`, `DELETE`, `Preview`, `Identifications.Validate`) y en las emisiones.
- `409 idempotency_in_progress`: solo en las emisiones, con la **misma** clave y los mismos bytes.
- Errores de red: en las lecturas y en las emisiones. Un `POST` sin clave (`Receipts.Email`, `Requeue`, `TestSMTP`, crear webhook o emisor, `RequestCertificateUpload`), los `PATCH` y la subida de la firma **nunca** se repiten tras un error de red: el resultado es desconocido y repetir podría duplicar.
- Un `500` y los demás `4xx` no se repiten nunca.

`eidos.WithRetryPolicy(eidos.RetryPolicy{})` apaga todo (útil si usted tiene su propia bandeja de salida).

## Sincronización por eventos

```go
cursor, stored := loadCursor(mode) // un cursor por modo: test y live son secuencias distintas
if !stored {
	// Primera vez, sin historia: parta del evento más reciente (0 si no hay
	// ninguno) y guárdelo YA, aunque sea 0; si no, la próxima corrida volvería a
	// pedir Last y se saltaría lo ocurrido entre medias.
	if cursor, err = client.Events.Last(ctx); err != nil {
		return err
	}
	saveCursor(mode, cursor)
}
for ev, err := range client.Events.Iterate(ctx, cursor, nil) {
	if err != nil {
		return err
	}
	handle(ev) // idempotente
	saveCursor(mode, ev.Sequence) // guárdelo después de procesar cada evento
}
```

`Iterate` entrega los eventos en orden ascendente y termina cuando no quedan más (no se queda escuchando: vuelva a llamarlo periódicamente). Eidos conserva los eventos 90 días. `Events.List` es la vista de lo reciente, para mirar, no para sincronizar.

## Webhooks

```go
func handler(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 5<<20)) // cuerpo crudo, antes de cualquier JSON
	if err != nil {
		http.Error(w, "cuerpo demasiado grande", http.StatusRequestEntityTooLarge)
		return
	}
	ev, err := webhooks.Verify(loadWebhookSecret(), r.Header.Get("Eidos-Signature"), body, time.Now())
	if err != nil {
		http.Error(w, "firma inválida", http.StatusBadRequest)
		return
	}
	enqueue(ev) // trabajo después; descarte repetidos por ev.ID
	w.WriteHeader(http.StatusNoContent)
}
```

`webhooks.Verify` exige los bytes crudos (no un objeto ya interpretado), compara en tiempo constante, tolera 5 minutos de diferencia (fijo) y no decodifica la llave de base64. Errores: `ErrMissingSecret`, `ErrMalformedHeader`, `ErrTimestamp`, `ErrSignature`, `ErrBody`. Lo que le toca a usted: las entregas son «al menos una vez», así que descarte repetidos por `id`; ordene por `Sequence`; responda 2xx en menos de 10 segundos y haga el trabajo después; no registre la firma ni el cuerpo.

## Modelos

Cada esquema del contrato es un tipo de `eidos` con su nombre en Go: las iniciales van en mayúsculas (`IssuerID`, `UploadURL`, `RUC`, `SRIAuthorizationLookup`) y cada constante de una enumeración lleva el nombre de su tipo como prefijo (`eidos.LicenseTierTrial`, `eidos.WaitBodyReasonQueued`).

## Decimales

Los montos son `eidos.Decimal` (alias `eidos.Money`): conservan su texto exacto (`"12.50"` sigue siendo `"12.50"`) y viajan como texto JSON. `eidos.ParseDecimal` solo acepta `-?[0-9]+(\.[0-9]+)?` (su error envuelve `eidos.ErrInvalidArgument` y `eidos.ErrDecimalSyntax`); para operar, `d.Decimal()` da un `shopspring/decimal`. Nunca use `float64` para dinero.

## Lo que el SDK no hace

- No registra nada: ni la clave, ni cabeceras, ni cuerpos, ni el enlace de subida de la firma. Los errores no incluyen cuerpos ni URL. Imprimir un cliente (`%v`, `%+v`, `slog`, `json`) muestra solo su modo.
- No reintenta un `POST` sin `Idempotency-Key` tras un error de red.
- No lee variables de entorno para su configuración (ni la clave, ni la URL base). El transporte por omisión, como el de `net/http`, sí respeta las variables estándar de proxy (`HTTPS_PROXY`, `NO_PROXY`); para evitarlo, pase con `eidos.WithHTTPClient` un `http.Client` cuyo `http.Transport` tenga `Proxy: nil`.
- No arma rutas a partir de texto escapado: `Client.Do` (para una ruta que aún no tenga servicio) solo acepta rutas `/v1/…` literales, sin `..`, `%`, consulta ni fragmento; los parámetros van en `Request.Query`.
- No sigue redirecciones, y envía `Authorization` solo a la URL base (`https`, salvo bucle local).
- No acepta `IdempotencyKey` en métodos que no sean `POST` ni en `/v1/certificate-uploads/`: la firma solo se sube con `Issuers.UploadCertificate`, que además limpia de sus errores el enlace, la clave del `.p12` y el cuerpo.

Para trazas, envuelva su propio `http.Client` (con un `http.RoundTripper` suyo) y páselo con `eidos.WithHTTPClient`: el SDK lo copia y no modifica el suyo. Qué registra ese transporte es responsabilidad suya: no deje salir `Authorization` ni cuerpos.

## Versión del contrato

`eidos.ContractSHA256` es el SHA-256 del contrato (`openapi/v1.json`) con que se generó esta versión; `eidos.Version` es la del SDK. Una función nueva de `/v1` llega al SDK después de desplegarse en Eidos. Con `scripts/check-contract` se sabe si Eidos cambió el contrato.

## Desarrollo

```sh
scripts/verify            # generate --check, formato, build, vet, staticcheck, pruebas con -race (cobertura mínima 80 %), govulncheck, gitleaks
scripts/verify --go       # solo Go
scripts/sync-openapi      # baja el contrato y los vectores en vivo y actualiza openapi/SOURCE.json
scripts/generate          # regenera go/internal/gen y los *_gen.go (herramientas fijadas en tools/go.mod)
scripts/check-contract    # 0 al día, 1 cambió, 2 sin red
scripts/release-go X.Y.Z [--dry-run]
```

No hay GitHub Actions: la verificación y la publicación son locales. La prueba contra la API real (`go test -tags eidosreal -run TestReal`) es opcional y exige un archivo de clave de pruebas fuera del repositorio (`EIDOS_SDK_TEST_KEY_FILE`) y un emisor de prueba (`EIDOS_SDK_TEST_ISSUER`); se niega con una clave `eid_live_`.

La sección de TypeScript llegará con su propio paquete.

## Seguridad y licencia

Vea [`SECURITY.md`](SECURITY.md) para reportar una vulnerabilidad. Licencia MIT.
