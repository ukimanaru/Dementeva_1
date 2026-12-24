const palette = ['#3578B5','#E5A347','#489F91','#8464A7','#D66D70','#8192A6'];
const charts = {};
const months = ['Январь','Февраль','Март','Апрель','Май','Июнь','Июль','Август','Сентябрь','Октябрь','Ноябрь','Декабрь'];
const rubles = new Intl.NumberFormat('ru-RU',{minimumFractionDigits:2,maximumFractionDigits:2});
async function updateChart(kind) {
  const form = document.getElementById(kind+'-form');
  const message = document.getElementById(kind+'-message');
  const rows = document.getElementById(kind+'-rows');
  message.textContent = 'Загрузка…';
  try {
    const response = await fetch('/api/stats/by-'+kind+'?'+new URLSearchParams(new FormData(form)));
    if (!response.ok) throw new Error(await response.text());
    const data = await response.json();
    if (charts[kind]) {charts[kind].destroy();delete charts[kind];}
    rows.replaceChildren();
    const labels = data.map(item => kind==='month' ? months[Number(item.label.slice(-2))-1] : item.label);
    data.forEach((item,i) => {
      const row=document.createElement('tr');
      for(const value of [labels[i],rubles.format(item.total)]) {const cell=document.createElement('td');cell.textContent=value;row.append(cell);}
      rows.append(row);
    });
    if(!data.some(item=>item.total>0)){message.textContent='За этот период расходов нет.';return;}
    if(typeof Chart==='undefined'){message.textContent='Графики недоступны; данные показаны в таблице.';return;}
    message.textContent='';
    charts[kind]=new Chart(document.getElementById(kind+'-chart'),{
      type:kind==='category'?'pie':'bar',
      data:{labels,datasets:[{label:'Расходы, ₽',data:data.map(item=>item.total),backgroundColor:kind==='category'?palette:'#3578B5'}]},
      options:{responsive:true,maintainAspectRatio:false,plugins:{legend:{display:kind==='category',position:'bottom'}},...(kind==='month'?{scales:{y:{beginAtZero:true}}}:{})}
    });
  } catch(error) {
    if(charts[kind]){charts[kind].destroy();delete charts[kind];}
    rows.replaceChildren();message.textContent='Не удалось получить статистику: '+error.message;
  }
}
for(const kind of ['category','month']){
  document.getElementById(kind+'-form').addEventListener('submit',event=>{event.preventDefault();updateChart(kind);});
  updateChart(kind);
}
