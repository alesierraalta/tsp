import { readFileSync } from 'node:fs';
import { Session } from './src/session.js';

function apply(session, line) {
  const [command, argument] = line.trim().split(/\s+/);
  let ok;
  switch (command) {
    case 'start':
      ok = session.start();
      break;
    case 'record':
      ok = session.recordPart(argument);
      break;
    case 'pause':
      ok = session.pause();
      break;
    case 'resume':
      ok = session.resume();
      break;
    case 'complete':
      ok = session.complete(Number(argument));
      break;
    default:
      ok = false;
  }
  return `${command}=${ok} state=${session.state}`;
}

const args = process.argv.slice(2);
if (args[0] === '--sequence') {
  const session = new Session();
  for (const line of readFileSync(args[1], 'utf8').split('\n')) {
    if (line.trim() === '') continue;
    console.log(apply(session, line));
  }
} else {
  const session = new Session();
  console.log(apply(session, args.join(' ')));
}
