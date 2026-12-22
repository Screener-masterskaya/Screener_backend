(() => {
    const root = document.querySelector("[data-profile-url]");
    if (!root) return;

    const status = root.querySelector("[data-profile-status]");
    const plot = root.querySelector("[data-profile-plot]");
    const table = root.querySelector("[data-profile-values]");
    const format = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });

    const validValue = (value, max) => Number.isFinite(value) && value >= 0 && value <= max;

    function wrapLabel(label) {
        const lines = [];
        let line = "";
        for (const word of label.split(/\s+/)) {
            if (line && line.length + word.length + 1 > 17) {
                lines.push(line);
                line = word;
            } else {
                line += (line ? " " : "") + word;
            }
        }
        if (line) lines.push(line);
        return lines;
    }

    function draw({ max_level: maxLevel, groups }) {
        if (!Number.isInteger(maxLevel) || maxLevel < 1 || !Array.isArray(groups) ||
            !groups.every(group => group && typeof group.name === "string" && group.name.trim() &&
                validValue(group.current, maxLevel) && validValue(group.target, maxLevel))) {
            throw new Error("Invalid profile response");
        }
        if (groups.length === 0) {
            status.textContent = "В этой матрице пока нет компетенций для отображения.";
            return;
        }

        const labels = groups.map(group => group.name);
        const narrow = () => plot.clientWidth < 520;
        plot.hidden = false;
        new Chart(plot.querySelector("canvas"), {
            type: "radar",
            data: {
                labels,
                datasets: [
                    {
                        label: "Текущий",
                        data: groups.map(group => group.current),
                        borderColor: "#4338ca",
                        backgroundColor: "rgba(67, 56, 202, 0.16)",
                        pointBackgroundColor: "#4338ca",
                    },
                    {
                        label: "Целевой",
                        data: groups.map(group => group.target),
                        borderColor: "#0f766e",
                        backgroundColor: "rgba(15, 118, 110, 0.1)",
                        pointBackgroundColor: "#0f766e",
                        borderDash: [5, 4],
                    },
                ],
            },
            options: {
                animation: false,
                maintainAspectRatio: false,
                interaction: { mode: "index", intersect: false },
                scales: {
                    r: {
                        min: 0,
                        max: maxLevel,
                        ticks: { precision: 0 },
                        pointLabels: {
                            callback: (label, index) => narrow() ? String(index + 1) : wrapLabel(label),
                        },
                    },
                },
                plugins: {
                    tooltip: {
                        callbacks: {
                            title: items => labels[items[0].dataIndex],
                            label: item => item.dataset.label + ": " + format.format(item.raw),
                            footer: () => "Максимум: " + format.format(maxLevel),
                        },
                    },
                },
            },
        });

        table.caption.textContent = "Значения по компетенциям · максимум " + format.format(maxLevel);
        groups.forEach((group, index) => {
            const row = table.tBodies[0].insertRow();
            const heading = document.createElement("th");
            heading.scope = "row";
            heading.textContent = (index + 1) + ". " + group.name;
            row.appendChild(heading);
            row.insertCell().textContent = format.format(group.current);
            row.insertCell().textContent = format.format(group.target);
        });
        table.hidden = false;
        status.hidden = true;
    }

    fetch(root.dataset.profileUrl, { headers: { Accept: "application/json" } })
        .then(response => {
            if (!response.ok) throw new Error("Profile request failed");
            return response.json();
        })
        .then(data => draw(root.dataset.profileField ? data[root.dataset.profileField] : data))
        .catch(() => {
            plot.hidden = true;
            table.hidden = true;
            status.hidden = false;
            status.textContent = "Профиль пока недоступен. Попробуйте обновить страницу позже.";
        });
})();
