local settings = 1
local worldAge = 0
local lines = {}
local clock = {
    getYear = function() return 1993 end,
    getMonth = function() return 6 end,
    getDay = function() return 8 end,
    getHour = function() return 9 end,
    getMinutes = function() return 15 end,
    getWorldAgeHours = function() return worldAge end,
}
function isServer() return true end
function getGameTime() return clock end
function getSandboxOptions() return {getTimeSinceApo = function() return settings end} end
function writeLog(_, line) lines[#lines + 1] = line end
local started
Events = {
    OnTick = {Add = function() end},
    OnServerStarted = {Add = function(fn) started = fn end},
}
dofile(assert(arg[1]))
started()
assert(lines[1] == "v2|world_weather|09:15|-|-|-|-|1993-07-09|0", lines[1])
settings = 7
worldAge = 49
started()
assert(lines[2] == "v2|world_weather|09:15|-|-|-|-|1993-07-09|182", lines[2])
print("Calendar fixture verified July 9, zero elapsed days, and a delayed sandbox start.")
