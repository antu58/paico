#!/usr/bin/env node
// Synthetic managed executable installed only in the temporary workspace test toolbox.
const {randomUUID} = require('node:crypto');
const args = process.argv.slice(2);
if (args[0] === '--version') console.log('codex-cli 0.179.0');
else if (args[0] === 'login' && args[1] === 'status') console.error('Logged in using ChatGPT');
else if (args[0] === 'exec' && args.includes('--json')) {
  console.log(JSON.stringify({type:'thread.started',thread_id:randomUUID()}));
  console.log(JSON.stringify({type:'item.completed',item:{type:'agent_message',text:'Fixture complete.'}}));
  console.log(JSON.stringify({type:'turn.completed'}));
} else process.exitCode = 1;
