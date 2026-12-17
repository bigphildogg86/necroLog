-- Run with the collector path as the first argument.
local path = assert(arg[1])
local options = {"injuries=true", "travel=true", "xp=true", "recipes=true",
    "occupation=true", "media=true"}
local lines, recipes = {}, {"Starter Recipe"}
local function javaList(items)
    return {size = function() return #items end, get = function(_, index) return items[index + 1] end}
end
local now, xp = 0, 20
local bitten, scratched, bleeding = false, false, false
local part = {
    bitten = function() return bitten end,
    scratched = function() return scratched end,
    bleeding = function() return bleeding end,
}
local knownMedia = {}
local driver
local vehicle = { getDriver = function() return driver end }
local currentVehicle
local player = {
    getUsername = function() return "lua-demo" end,
    isDead = function() return false end,
    getBodyDamage = function() return {getBodyParts = function() return javaList({part}) end} end,
    getVehicle = function() return currentVehicle end,
    getDescriptor = function() return {getCharacterProfession = function()
        return {getName = function() return "carpenter" end}
    end} end,
    getXp = function() return {getXP = function() return xp end} end,
    getKnownRecipes = function() return javaList(recipes) end,
    isKnownMediaLine = function(_, id) return knownMedia[id] end,
}
local interactions = {checkPlayer = function(_, id)
    if knownMedia[id] then return end
    knownMedia[id] = true
    if id == "guide" then xp = xp + 1.25 end
end}
ISRadioInteractions = {getInstance = function() return interactions end}
function isServer() return true end
function getFileReader()
    local offset = 0
    return {readLine = function()
        offset = offset + 1
        return options[offset]
    end, close = function() end}
end
function writeLog(_, line) lines[#lines + 1] = line end
function getTimestampMs() return now end
function getOnlinePlayers() return javaList({player}) end
PerkFactory = {PerkList = javaList({{getType = function() return "Woodwork" end}})}
local tick, start
Events = {
    OnTick = {Add = function(fn) tick = fn end},
    OnServerStarted = {Add = function(fn) start = fn end},
}
package.preload["RadioCom/ISRadioInteractions"] = function() return ISRadioInteractions end
dofile(path)
start()
tick()
assert(#lines == 3, "baseline should only report injury, travel and occupation")
bitten, scratched, bleeding = true, true, true
currentVehicle = vehicle
driver = player
xp = 23.5
recipes[#recipes + 1] = "Test Recipe"
now = 16000
tick()
interactions.checkPlayer(player, "guide", "sample-effect")
interactions.checkPlayer(player, "guide", "sample-effect")
interactions.checkPlayer(player, "silent", "sample-with-no-effect")
now = 32000
driver = nil
tick()
local expected = {
    ["v1|injuries|lua-demo|0|0|0"] = 1,
    ["v1|injuries|lua-demo|1|1|1"] = 1,
    ["v1|travel_mode|lua-demo|on_foot"] = 1,
    ["v1|travel_mode|lua-demo|driver"] = 1,
    ["v1|travel_mode|lua-demo|passenger"] = 1,
    ["v1|xp_gain|lua-demo|Woodwork|3500"] = 1,
    ["v1|xp_gain|lua-demo|Woodwork|1250"] = 1,
    ["v1|occupation|lua-demo|carpenter"] = 1,
    ["v1|recipe_learned|lua-demo|Test Recipe"] = 1,
    ["v1|media_training|lua-demo|guide|1250"] = 1,
}
for _, line in ipairs(lines) do
    assert(expected[line] == 1, "unexpected or duplicate line: " .. line)
    expected[line] = 0
end
for line, count in pairs(expected) do
    assert(count == 0, "missing line: " .. line)
end
print("Collector fixture verified " .. #lines .. " records across all six signals.")
