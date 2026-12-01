import { once } from "node:events";
import { cp, mkdir, mkdtemp, realpath, rm } from "node:fs/promises";
import { get } from "node:http";
import { tmpdir } from "node:os";
import { join, relative, sep } from "node:path";
import { finished } from "node:stream/promises";
import { fileURLToPath, pathToFileURL } from "node:url";
import { isDeepStrictEqual } from "node:util";
import { createAdapter, seed } from "./adapter.mjs";

const root = await realpath(fileURLToPath(new URL("../../../../../", import.meta.url)));
const corpus = process.env.RUNTIME_PILOT_CASES ?? join(root, "bench/cases");
const project = join(corpus, "n20-batched-query-amplification");
const variants = [["defective", "fixture"], ["fixed", "fix/all"]];
const sizes = [3, 25];

async function observe(url) {
	const response = await new Promise((resolve, reject) => {
		get(url, { signal: AbortSignal.timeout(5000) }, resolve).once("error", reject);
	});
	const status = response.statusCode;
	if (status < 200 || status >= 300) {
		// Watch for premature close before discarding the error body.
		const responseFinished = finished(response);
		response.resume();
		await responseFinished;
		return null;
	}
	response.setEncoding("utf8");
	let payload = "";
	for await (const chunk of response) payload += chunk;
	const body = JSON.parse(payload);
	if (!body || !Number.isInteger(body.reads) || !Array.isArray(body.result)) return null;
	return { status, reads: body.reads, result: body.result };
}

async function serve(ReportService, run) {
	const server = createAdapter(ReportService);
	server.listen(0, "127.0.0.1");
	await once(server, "listening");
	try {
		await run(`http://127.0.0.1:${server.address().port}`);
	} finally {
		const closed = once(server, "close");
		server.close();
		server.closeAllConnections?.();
		await closed;
	}
}

async function measureVariant(variant, ReportService) {
	let failures = 0;
	const check = async (target, url, expected, budget, knownReads) => {
		const observation = await observe(url);
		if (!observation) throw new Error(`no observation for ${variant} ${target}`);
		const payload = isDeepStrictEqual(observation.result, expected);
		const correct = observation.status === 200 && payload;
		const verdict = correct && observation.reads === budget ? "GREEN" : "RED";
		console.log(`${variant} ${target} status=${observation.status} payload=${payload ? "ok" : "mismatch"} reads=${observation.reads} budget=${budget} verdict=${verdict}`);
		if (!correct || observation.reads !== knownReads) failures++;
	};

	await serve(ReportService, async (url) => {
		for (const size of sizes) {
			const { orders, items } = seed(size);
			const expected = orders.map((o) => ({ ...o, items: items.filter((i) => i.orderId === o.id) }));
			await check(`listing-${size}`, `${url}/orders?size=${size}`, expected, 2, variant === "fixed" ? 2 : size + 1);
		}
		const memo = { paid: 13, pending: 12 };
		await check("memo-control", `${url}/counts?size=25`, [memo, memo], 1, 1);
	});
	return failures;
}

async function main() {
	const temp = await realpath(tmpdir());
	const rel = relative(root, temp);
	if (rel === "" || (!rel.startsWith(`..${sep}`) && rel !== ".." && !rel.startsWith(sep))) {
		throw new Error("temp root is inside the repository");
	}
	const scratch = await mkdtemp(join(temp, "runtime-pilot-order-report-"));
	let failures = 0;
	try {
		console.log("recipe=order-report contract=bench/cases/n20-batched-query-amplification/fixture/README.md variants=fixture,fix/all");
		for (const [variant, overlay] of variants) {
			const tree = join(scratch, variant);
			await mkdir(tree);
			await cp(join(project, "fixture"), tree, { recursive: true });
			if (overlay !== "fixture") await cp(join(project, overlay), tree, { recursive: true, force: true });
			const { ReportService } = await import(pathToFileURL(join(tree, "src/report.js")).href);
			failures += await measureVariant(variant, ReportService);
		}
		const checks = variants.length * (sizes.length + 1);
		console.log(`checks=${checks} mismatched=${failures}\nRESULT ${failures ? "FAIL" : "PASS"}`);
		process.exitCode = failures ? 1 : 0;
	} finally {
		await rm(scratch, { recursive: true, force: true });
	}
}

main().catch((error) => {
	console.error(`unavailable: ${error.message}`);
	process.exitCode = 2;
});
