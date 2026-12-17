if not isServer() then return end

local recorded = setmetatable({}, { __mode = "k" })
local latestKills = setmetatable({}, { __mode = "k" })
local nextSample = 0
local sampleIntervalMs = 30000

local function recordKills(character, final)
    if recorded[character] then return end
    local name = character:getUsername()
    local kills = character:getZombieKills()
    if type(name) ~= "string" or name == "" or name:find("[%c|]") then return end
    if type(kills) ~= "number" or kills < 0 or kills > 2147483647 or kills % 1 ~= 0 then return end

    if final then
        writeLog("necrolog", string.format("v1|player_death|%s|%d", name, kills))
        recorded[character] = true
    elseif latestKills[character] ~= kills then
        writeLog("necrolog", string.format("v1|player_kills|%s|%d", name, kills))
        latestKills[character] = kills
    end
end

Events.OnTick.Add(function()
    local now = getTimestampMs()
    if now < nextSample then return end
    nextSample = now + sampleIntervalMs
    local players = getOnlinePlayers()
    if not players then return end
    for index = 0, players:size() - 1 do
        local player = players:get(index)
        if player and not player:isDead() then recordKills(player, false) end
    end
end)

Events.OnCharacterDeath.Add(function(character)
    if character and instanceof(character, "IsoPlayer") then recordKills(character, true) end
end)
Events.OnServerStarted.Add(function()
    writeLog("necrolog", "v1|ready")
end)
