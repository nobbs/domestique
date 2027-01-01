/**
 * Writes a Brotli copy beside every code file of the built bundle.
 *
 * Runs at the end of `pnpm run build`. The service embeds the copies and sends
 * them to browsers that accept Brotli, so nothing is compressed per request.
 * Fonts and images are left out: their formats are compressed already.
 */

import { readdir, readFile, writeFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { brotliCompress, constants } from "node:zlib";

const bundle = fileURLToPath(new URL("../dist/bundle/", import.meta.url));
const compress = promisify(brotliCompress);

const files = (await readdir(bundle, { recursive: true })).filter((file) =>
  /\.(?:js|css|wasm)$/.test(file),
);

await Promise.all(
  files.map(async (file) => {
    const content = await readFile(bundle + file);
    const compressed = await compress(content, {
      params: { [constants.BROTLI_PARAM_SIZE_HINT]: content.length },
    });
    await writeFile(`${bundle}${file}.br`, compressed);
    console.log(`${file}.br ${content.length} -> ${compressed.length} bytes`);
  }),
);
