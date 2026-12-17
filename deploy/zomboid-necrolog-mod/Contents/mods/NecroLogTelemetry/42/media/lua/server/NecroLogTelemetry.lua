if not isServer() then return end

local recorded = setmetatable({}, { __mode = "k" })
local latestObservation = setmetatable({}, { __mode = "k" })
local nextSample = 0
local sampleIntervalMs = 30000
local nextDriverSample = 0
local driverVehicles = setmetatable({}, { __mode = "k" })
local driverSampling = false
local settings = getFileReader("necrolog-roadkills.txt", false)
if settings then
    driverSampling = settings:readLine() == "enabled=true"
    settings:close()
end

local function recordKills(character, final, driverSample)
    if recorded[character] then return end
    local name = character:getUsername()
    local kills = character:getZombieKills()
    if type(name) ~= "string" or name == "" or name:find("[%c|]") then return end
    if type(kills) ~= "number" or kills < 0 or kills > 2147483647 or kills % 1 ~= 0 then return end

    local descriptor = character:getDescriptor()
    local fullName = descriptor and descriptor:getFullname()
    local suffix = ""
    if type(fullName) == "string" and #fullName <= 128 then
        fullName = fullName:gsub("[%c|]", " "):match("^%s*(.-)%s*$")
        if fullName ~= "" then suffix = "|" .. fullName end
    end

    local observation = string.format("%s|%d%s", name, kills, suffix)
    if final then
        writeLog("necrolog", "v1|player_death|" .. observation)
        recorded[character] = true
    elseif driverSample then
        writeLog("necrolog", "v1|" .. driverSample .. "|" .. observation)
        latestObservation[character] = observation
    elseif latestObservation[character] ~= observation then
        writeLog("necrolog", "v1|player_kills|" .. observation)
        latestObservation[character] = observation
    end
end

Events.OnTick.Add(function()
    local now = getTimestampMs()
    local periodic = now >= nextSample
    local sampleDriver = driverSampling and now >= nextDriverSample
    if not periodic and not sampleDriver then return end
    if periodic then nextSample = now + sampleIntervalMs end
    if sampleDriver then nextDriverSample = now + 250 end
    local players = getOnlinePlayers()
    if not players then return end
    for index = 0, players:size() - 1 do
        local player = players:get(index)
        if player and not player:isDead() then
            if sampleDriver then
                local driven = player:getVehicle()
                if driven and driven:getDriver() ~= player then driven = nil end
                local previous = driverVehicles[player]
                if previous ~= driven then
                    if previous then recordKills(player, false, "driver_exit") end
                    if driven then recordKills(player, false, "driver_enter") end
                    driverVehicles[player] = driven
                end
            end
            if periodic then recordKills(player, false) end
        end
    end
end)

Events.OnCharacterDeath.Add(function(character)
    if character and instanceof(character, "IsoPlayer") then recordKills(character, true) end
end)
Events.OnServerStarted.Add(function()
    writeLog("necrolog", "v1|ready")
end)
