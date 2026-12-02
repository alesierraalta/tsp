import { createServer } from "node:http";

// Test-owned loopback adapter; the listing and status logic are the actual fixture implementation.
export function seed(size) {
	const orders = Array.from({ length: size }, (_, i) => ({
		id: `order-${i + 1}`, status: i % 2 === 0 ? "paid" : "pending",
	}));
	const items = orders.map(({ id }) => ({ orderId: id, sku: `sku-${id}` }));
	return { orders, items };
}

export function createAdapter(ReportService) {
	return createServer((request, response) => {
		const url = new URL(request.url, "http://127.0.0.1");
		const size = Number(url.searchParams.get("size"));
		if (!["/orders", "/counts"].includes(url.pathname) || !Number.isInteger(size) || size < 1 || size > 50) {
			response.writeHead(400).end();
			return;
		}
		// Construction, the call and serialization all stay inside the guard: a crash must become
		// the documented unavailable result, never evidence of query amplification.
		let payload;
		try {
			const { orders, items } = seed(size);
			let reads = 0;
			const service = new ReportService({
				orders() { reads++; return orders; },
				itemsFor(id) { reads++; return items.filter((item) => item.orderId === id); },
				itemsForOrders(ids) { reads++; return items.filter((item) => ids.includes(item.orderId)); },
			});
			const result = url.pathname === "/orders"
				? service.listOrders({})
				: [service.statusCounts(), service.statusCounts()];
			payload = JSON.stringify({ result, reads });
		} catch {
			response.writeHead(500).end();
			return;
		}
		response.writeHead(200, { "content-type": "application/json" }).end(payload);
	});
}
