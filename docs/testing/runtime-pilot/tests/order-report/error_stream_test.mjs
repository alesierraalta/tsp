import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFile, mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// A server that cuts off an error response must produce a controlled unavailable observation.
const work = await mkdtemp(join(tmpdir(), "tsp-order-report-error-stream-"));
try {
	const probeDir = join(work, "copy/docs/testing/runtime-pilot/tests/order-report");
	await mkdir(probeDir, { recursive: true });
	await copyFile(new URL("./probe_test.mjs", import.meta.url), join(probeDir, "probe_test.mjs"));
	await writeFile(join(probeDir, "adapter.mjs"), `
import { createServer } from "node:http";
export const seed = () => ({ orders: [], items: [] });
export const createAdapter = () => createServer((_request, reply) => {
	const partialBody = "incomplete";
	const unsentBytes = 22;
	reply.writeHead(500, { "content-length": Buffer.byteLength(partialBody) + unsentBytes });
	reply.write(partialBody);
	// Let the client start reading the body before closing with bytes still owed.
	const abort = setTimeout(() => reply.destroy(), 100);
	reply.once("close", () => clearTimeout(abort));
});
`);
	const result = spawnSync(process.execPath, [join(probeDir, "probe_test.mjs")], {
		encoding: "utf8",
		timeout: 10_000,
		env: {
			HOME: work,
			TMPDIR: work,
			RUNTIME_PILOT_CASES: fileURLToPath(new URL("../../../../../bench/cases", import.meta.url)),
		},
	});
	if (result.error) throw result.error;
	assert.equal(result.status, 2, result.stderr);
	assert.equal(result.stdout, "recipe=order-report contract=bench/cases/n20-batched-query-amplification/fixture/README.md variants=fixture,fix/all\n");
	assert.match(result.stderr, /^unavailable: (aborted|Premature close)\n$/);
	console.log("order-report truncated HTTP 500: unavailable (exit 2)");
} finally {
	await rm(work, { recursive: true, force: true });
}
