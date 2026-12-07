import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { execSync } from 'node:child_process';
import { createRequire } from 'node:module';

export function resolvePlaywright() {
  const require = createRequire(import.meta.url);
  const candidates = [];
  if (process.env.SCREEN_FLOW_PLAYWRIGHT_DIR) {
    candidates.push(path.join(process.env.SCREEN_FLOW_PLAYWRIGHT_DIR, 'playwright'));
  } else {
    candidates.push(path.join(process.cwd(), 'node_modules', 'playwright'));
  }
  if (process.env.SCREEN_FLOW_NO_GLOBAL_PLAYWRIGHT !== '1') {
    try {
      const globalRoot = execSync('npm root -g', { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
      if (globalRoot) {
        candidates.push(path.join(globalRoot, 'playwright'));
      }
    } catch {
      // ignore if npm is unavailable
    }
  }
  for (const candidate of candidates) {
    try {
      return require(candidate);
    } catch {
      // try next
    }
  }
  return null;
}

export function startServer(caseDir, variant) {
  const fixtureDir = path.join(caseDir, 'fixture');
  const fixDir = path.join(caseDir, 'fix', 'all');
  const mime = { '.html': 'text/html', '.js': 'application/javascript', '.css': 'text/css' };
  const server = http.createServer((req, res) => {
    const reqPath = req.url === '/' ? 'index.html' : req.url.replace(/^\/+/, '');
    const fixCandidate = path.join(fixDir, reqPath);
    const filePath = variant === 'fix' && fs.existsSync(fixCandidate)
      ? fixCandidate
      : path.join(fixtureDir, reqPath);
    if (!fs.existsSync(filePath)) {
      res.writeHead(404);
      res.end('Not found');
      return;
    }
    const ext = path.extname(filePath);
    res.writeHead(200, { 'Content-Type': mime[ext] || 'application/octet-stream' });
    fs.createReadStream(filePath).pipe(res);
  });
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address();
      resolve({ server, url: `http://127.0.0.1:${port}/` });
    });
  });
}
