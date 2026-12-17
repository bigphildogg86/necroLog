local collector = assert(arg[1], "pass the kill collector file")
local tick, death
local logged, now = {}, 0
local kills, vehicle, driver = 1, nil, nil
local car = { getDriver = function() return driver end }
local character = {
    getUsername = function() return "testkiller" end,
    getZombieKills = function() return kills end,
    getDescriptor = function() return { getFullname = function() return "Marcellus Stovall" end } end,
    getVehicle = function() return vehicle end,
    isDead = function() return false end,
}
function isServer() return true end
function getFileReader() return { readLine = function() return "enabled=true" end, close = function() end } end
function getOnlinePlayers() return { size = function() return 1 end, get = function() return character end } end
function getTimestampMs() return now end
function instanceof(_, name) return name == "IsoPlayer" end
function writeLog(_, text) logged[#logged + 1] = text end
Events = {
    OnTick = { Add = function(fn) tick = fn end },
    OnCharacterDeath = { Add = function(fn) death = fn end },
    OnServerStarted = { Add = function() end },
}
dofile(collector)
tick()
vehicle, now = car, 250
tick()
assert(#logged == 1, "passenger should not open a driver stint")
driver, now = character, 500
tick()
kills, now = 3, 750
tick()
vehicle, now = nil, 1000
tick()
now = 1250
tick()
death(character)
death(character)
assert(#logged == 4, table.concat(logged, "\n"))
assert(logged[1] == "v1|player_kills|testkiller|1|Marcellus Stovall")
assert(logged[2] == "v1|driver_enter|testkiller|1|Marcellus Stovall")
assert(logged[3] == "v1|driver_exit|testkiller|3|Marcellus Stovall")
assert(logged[4] == "v1|player_death|testkiller|3|Marcellus Stovall")
print("Driver transitions and final kill sample passed")
