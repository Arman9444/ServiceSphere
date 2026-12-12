import { z } from "zod";

/**
 * Zod 4 probes `new Function("")` when a schema is created to decide whether it may JIT-compile
 * object parsers. Under our Content-Security-Policy (no 'unsafe-eval') that probe is blocked and
 * reported as a CSP violation, so turn the JIT off before any schema exists. Import `z` from
 * here, never from "zod" directly.
 */
z.config({ jitless: true });

export { z };
