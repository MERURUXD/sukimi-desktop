// Only run in the rolling build's disposable checkout.
const fs = require('node:fs')
const config = JSON.parse(fs.readFileSync('mygo.json', 'utf8'))
config.icon = 'resources/icon-dev.png'
config.macos.icon = 'design/brand/Dev.icon'
fs.writeFileSync('mygo.json', JSON.stringify(config, null, 2) + '\n')
